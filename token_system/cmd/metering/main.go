package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"token_system/internal/appconf"
	"token_system/internal/metering"
	"token_system/internal/store"
	"token_system/internal/tokenstore"
	"token_system/internal/usage"

	"github.com/redis/go-redis/v9"
	"github.com/segmentio/kafka-go"
)

func main() {
	cfg := appconf.Load()
	brokers := usage.ParseBrokers(cfg.KafkaBrokers)
	if len(brokers) == 0 {
		log.Fatal("metering: KAFKA_BROKERS is required")
	}
	st, err := store.Open(cfg.MySQLDSN)
	if err != nil {
		log.Fatalf("mysql: %v", err)
	}
	defer st.Close()
	if err := st.Migrate(); err != nil {
		log.Fatalf("migrate: %v", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := usage.EnsureTopics(ctx, brokers, cfg.KafkaTopic, cfg.KafkaDLTTopic, cfg.KafkaSettledTopic); err != nil {
		log.Printf("metering topics: %v", err)
	}

	var rdb *redis.Client
	if client, err := tokenstore.TryRedisAuth(cfg.RedisAddr, cfg.RedisPassword); err != nil {
		log.Printf("metering redis unavailable (%v); DB unique key still dedups", err)
	} else {
		rdb = client
		defer rdb.Close()
	}

	dlt, err := usage.NewKafkaEmitter(brokers, cfg.KafkaDLTTopic)
	if err != nil {
		log.Printf("metering dlt producer: %v", err)
	} else {
		defer dlt.Close()
	}

	var settled usage.Emitter
	if se, err := usage.NewKafkaEmitter(brokers, cfg.KafkaSettledTopic); err != nil {
		log.Printf("metering settled producer: %v", err)
	} else {
		settled = se
		defer se.Close()
	}
	proc := &metering.Processor{Sink: st, RDB: rdb, DLT: dlt, Settled: settled}
	reader := kafka.NewReader(kafka.ReaderConfig{
		Brokers:        brokers,
		GroupID:        cfg.KafkaGroup,
		Topic:          cfg.KafkaTopic,
		StartOffset:    kafka.FirstOffset,
		MinBytes:       1,
		MaxBytes:       10e6,
		MaxWait:        500 * time.Millisecond,
		CommitInterval: 0,
		QueueCapacity:  256,
	})
	defer reader.Close()

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok":    true,
			"topic": cfg.KafkaTopic,
			"group": cfg.KafkaGroup,
		})
	})
	mux.HandleFunc("/internal/v1/usage/report", metering.ReportHandler(proc))
	hs := &http.Server{Addr: cfg.MeteringAddr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		log.Printf("metering health on %s", cfg.MeteringAddr)
		if err := hs.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("metering http: %v", err)
		}
	}()
	go func() {
		<-ctx.Done()
		sh, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = hs.Shutdown(sh)
	}()

	log.Printf("metering consuming topic=%s group=%s brokers=%v", cfg.KafkaTopic, cfg.KafkaGroup, brokers)
	const maxAttempts = 3
	for {
		msg, err := reader.FetchMessage(ctx)
		if err != nil {
			if ctx.Err() != nil {
				log.Printf("metering stopped")
				return
			}
			log.Printf("metering fetch: %v", err)
			time.Sleep(500 * time.Millisecond)
			continue
		}
		ev, decErr := metering.DecodeEvent(msg.Value)
		if decErr != nil {
			proc.Fail(ctx, usage.Event{RequestID: string(msg.Key)}, decErr, 1)
			if err := reader.CommitMessages(ctx, msg); err != nil {
				log.Printf("metering commit: %v", err)
			}
			continue
		}
		var handleErr error
		attempts := 0
		for attempts = 1; attempts <= maxAttempts; attempts++ {
			handleErr = proc.Handle(ctx, ev, attempts)
			if handleErr == nil {
				break
			}
			time.Sleep(time.Duration(80*attempts) * time.Millisecond)
		}
		if handleErr != nil {
			proc.Fail(ctx, ev, handleErr, attempts-1)
		}
		if err := reader.CommitMessages(ctx, msg); err != nil {
			log.Printf("metering commit request_id=%s: %v", ev.RequestID, err)
		}
	}
}
