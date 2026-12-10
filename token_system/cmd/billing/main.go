package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"token_system/internal/appconf"
	"token_system/internal/billing"
	"token_system/internal/catalog"
	"token_system/internal/clustertask"
	"token_system/internal/commerce"
	"token_system/internal/compute"
	"token_system/internal/ha"
	"token_system/internal/inventory"
	"token_system/internal/notify"
	"token_system/internal/observe"
	"token_system/internal/store"
	"token_system/internal/tokenstore"
	"token_system/internal/usage"

	"github.com/redis/go-redis/v9"
)

func main() {
	cfg := appconf.Load()
	st, err := store.Open(cfg.MySQLDSN)
	if err != nil {
		log.Fatalf("mysql: %v", err)
	}
	defer st.Close()
	if err := st.Migrate(); err != nil {
		log.Fatalf("migrate: %v", err)
	}

	billStore := billing.NewStore(st.DB)
	if err := billStore.BackfillAccounts(context.Background()); err != nil {
		log.Printf("billing backfill accounts: %v", err)
	}
	svc := billing.NewService(billStore)
	svc.HoldTTL = cfg.HoldTTL
	svc.AllowTestTopup = cfg.AllowTestTopup
	catStore := catalog.NewStore(st.DB)
	if err := catStore.SeedCatalog(); err != nil {
		log.Printf("catalog seed: %v", err)
	}
	cat := catalog.NewService(catStore)
	book := &inventory.DB{SQL: st.DB, NodeGPU: cfg.GPUAllocation == "node"}
	cat.Storage = catalog.ObservedStorage{Book: book}
	cat.Network = catalog.ObservedNetwork{Book: book}
	cat.Inventory = book
	cat.InventorySource = cfg.InventorySource
	cat.NodeGPU = cfg.GPUAllocation == "node"
	log.Printf("inventory source for storage/network stock: %s; GPU allocation: %s", cfg.InventorySource, cfg.GPUAllocation)
	if cfg.ProvisionExecutor == "agent" {
		cat.Tasks = clustertask.NewSQL(st.DB)
		cat.TaskWait = cfg.ProvisionTaskWait
		wait := cfg.ProvisionTaskWait
		if wait <= 0 {
			wait = clustertask.DefaultDeadline
		}
		log.Printf("provision executor: agent (task wait %s)", wait)
	} else {
		log.Printf("provision executor: local")
	}
	cat.Compute = catalog.ComputeClientAlloc{Client: compute.NewClient(cfg.ComputeURL)}
	cat.Billing = catalog.ChargeFunc(func(ctx context.Context, in catalog.DirectChargeReq) error {
		return svc.DirectCharge(ctx, billing.DirectChargeReq{
			TenantID:     in.TenantID,
			RequestID:    in.RequestID,
			SKUCode:      in.SKUCode,
			Kind:         in.Kind,
			Amount:       in.Amount,
			PriceVersion: in.PriceVersion,
			Strict:       in.Strict,
			CashOnly:     in.CashOnly,
		})
	})
	cat.Credits = catalog.GrantFunc(func(ctx context.Context, in catalog.GrantWalletReq) error {
		_, err := svc.GrantWallet(ctx, billing.GrantWalletReq{
			TenantID:  in.TenantID,
			Kind:      in.Kind,
			BundleID:  in.BundleID,
			OrderNo:   in.OrderNo,
			Remaining: in.Remaining,
			Currency:  in.Currency,
			ExpireAt:  in.ExpireAt,
		})
		return err
	})
	com := commerce.NewService(commerce.NewStore(st.DB), svc)
	com.Catalog = cat
	com.DefaultPSP = cfg.PSPDefault
	com.Sandbox = cfg.PSPSandbox
	com.PayTimeout = cfg.PSPQueryTimeout
	if d, err := billing.ParseMoney(cfg.PSPUnverifiedMax); err == nil {
		com.UnverifiedMax = d
	}
	wechat := commerce.NewWeChatProvider(cfg.PSPHMACSecret, cfg.PSPNotifyBase, cfg.PSPSandbox)
	alipay := commerce.NewAlipayProvider(cfg.PSPHMACSecret, cfg.PSPNotifyBase, cfg.PSPSandbox)
	com.Providers = commerce.NewProviderRegistry(cfg.PSPDefault, map[string]commerce.PaymentProvider{
		commerce.PSPManual: commerce.ManualProvider{},
		commerce.PSPWeChat: wechat,
		commerce.PSPAlipay: alipay,
	})
	cat.Orders = catalog.CompleteFunc(com.CompletePaidOrder)
	if d, err := billing.ParseMoney(cfg.ReconThreshold); err == nil && !d.IsZero() {
		com.Threshold = d
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if cfg.ProvisionExecutor == "agent" {
		go cat.RunAgentDriver(ctx)
	}

	var rdb *redis.Client
	if client, err := tokenstore.TryRedisAuth(cfg.RedisAddr, cfg.RedisPassword); err != nil {
		log.Printf("billing redis unavailable (%v); sweeper will recycle by expire_at only", err)
	} else {
		rdb = client
		defer rdb.Close()
	}
	com.Alerts = &observe.Alerts{RDB: rdb}
	com.GraceDays = cfg.GraceDays
	com.DueDays = cfg.BillDueDays
	notes := notify.New(st.DB, notify.LogMailer{}, cfg.NotifyFeishuURL)
	com.Notices = notes
	cat.Notices = notes
	if rdb != nil {
		com.Tokens = tokenstore.NewInvalidator(tokenstore.NewRedisCache(rdb, cfg.TokenCacheTTL, cfg.TokenRevokedTTL))
	}
	if err := com.RepairStatementArrears(ctx); err != nil {
		log.Printf("billing statement repair: %v", err)
	}

	go (&billing.Sweeper{Svc: svc, RDB: rdb, HoldTTL: cfg.HoldTTL, Lease: ha.Lease{RDB: rdb, Name: "billing-sweeper", TTL: 12 * time.Second}}).Run(ctx)
	go (&commerce.Job{Svc: com, RDB: rdb, Interval: cfg.BillJobInterval, Lease: ha.Lease{RDB: rdb, Name: "billing-job", TTL: 2 * time.Minute}}).Run(ctx)
	go notes.Run(ctx, rdb)
	worker := &billing.Worker{Svc: svc, RDB: rdb, Lease: ha.Lease{RDB: rdb, Name: "billing-poll", TTL: 8 * time.Second}}
	go worker.Poll(ctx)

	brokers := usage.ParseBrokers(cfg.KafkaBrokers)
	if len(brokers) > 0 {
		if err := usage.EnsureTopics(ctx, brokers, cfg.KafkaSettledTopic); err != nil {
			log.Printf("billing settled topic: %v", err)
		}
		go worker.Consume(ctx, brokers, cfg.KafkaSettledTopic, cfg.KafkaBillingGroup)
	} else {
		log.Printf("billing kafka off; charge uses usage_event poller")
	}

	api := &billing.HTTPAPI{Svc: svc}
	mux := api.Mux()
	commerce.Register(mux, com)
	hs := &http.Server{
		Addr:              cfg.BillingAddr,
		Handler:           mux,
		ReadHeaderTimeout: 8 * time.Second,
	}
	go func() {
		<-ctx.Done()
		sh, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = hs.Shutdown(sh)
	}()
	log.Printf("billing domain listening on %s (funds SQL stays here; test_topup=%v)", cfg.BillingAddr, cfg.AllowTestTopup)
	if err := hs.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}
