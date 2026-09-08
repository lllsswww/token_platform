package main

import (
	"log"
	"net/http"

	"token_system/internal/appconf"
	"token_system/internal/controlplane"
	"token_system/internal/secret"
	"token_system/internal/store"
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
	srv := &controlplane.Server{
		Store:   st,
		Sealer:  sealer,
		WebDist: cfg.WebDist,
	}
	log.Printf("control plane listening on %s", cfg.ControlPlaneAddr)
	if err := http.ListenAndServe(cfg.ControlPlaneAddr, srv.Engine()); err != nil {
		log.Fatal(err)
	}
}
