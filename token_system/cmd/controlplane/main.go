package main

import (
	"log"
	"net/http"

	"token_system/internal/appconf"
	"token_system/internal/controlplane"
	"token_system/internal/secret"
	"token_system/internal/store"
	"token_system/internal/tokenstore"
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
	sealer, err := secret.NewLocalAES(cfg.LocalSecretKey)
	if err != nil {
		log.Fatalf("secret: %v", err)
	}

	var cache tokenstore.Cache
	if rdb, err := tokenstore.TryRedis(cfg.RedisAddr); err != nil {
		log.Printf("token cache: redis unavailable (%v); revoke still hits DB on next lookup", err)
	} else {
		cache = tokenstore.NewRedisCache(rdb, cfg.TokenCacheTTL, cfg.TokenRevokedTTL)
		log.Printf("token cache: redis %s", cfg.RedisAddr)
		defer rdb.Close()
	}

	srv := &controlplane.Server{
		Store:   st,
		Sealer:  sealer,
		WebDist: cfg.WebDist,
		Tokens:  tokenstore.NewInvalidator(cache),
	}
	log.Printf("control plane listening on %s", cfg.ControlPlaneAddr)
	if err := http.ListenAndServe(cfg.ControlPlaneAddr, srv.Engine()); err != nil {
		log.Fatal(err)
	}
}
