package ai

import (
	"fmt"

	"token_system/internal/objectstore"
	"token_system/internal/store"
)

type Service struct {
	Store           *store.Store
	Objects         objectstore.Store
	Embedder        Embedder
	Vectors         VectorStore
	Gateway         *Gateway
	Tools           *Registry
	ChatModel       string
	DefaultMaxSteps int
}

type platformError struct {
	status int
	code   string
	msg    string
}

func (e platformError) Error() string {
	if e.msg != "" {
		return e.msg
	}
	return e.code
}

func asPlatform(err error) (platformError, bool) {
	if err == nil {
		return platformError{}, false
	}
	pe, ok := err.(platformError)
	return pe, ok
}

func (s *Service) ready() error {
	if s == nil || s.Store == nil {
		return fmt.Errorf("ai service not configured")
	}
	if s.Embedder == nil {
		s.Embedder = HashEmbedder{}
	}
	if s.Vectors == nil {
		s.Vectors = SQLVectors{Store: s.Store}
	}
	if s.DefaultMaxSteps <= 0 {
		s.DefaultMaxSteps = 20
	}
	if s.ChatModel == "" {
		s.ChatModel = "demo-gpu"
	}
	if s.Tools == nil {
		s.Tools = &Registry{Store: s.Store, Search: s.searchTenant}
	} else if s.Tools.Search == nil {
		s.Tools.Search = s.searchTenant
	}
	return nil
}
