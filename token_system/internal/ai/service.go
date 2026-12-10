package ai

import (
	"context"
	"fmt"

	"token_system/internal/objectstore"
	"token_system/internal/observe"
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
	Tracer          *observe.Tracer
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

func (s *Service) stepBase(parent string, tenantID int64, studio string, index int, kind string) observe.Step {
	st := observe.Step{
		Index:           index,
		Type:            kind,
		ParentRequestID: parent,
		TenantID:        tenantID,
	}
	if tenantID > 0 {
		st.StudioConversationID = studio
	}
	return st
}

func (s *Service) recordSteps(ctx context.Context, parentID string, steps []observe.Step) {
	if s == nil || s.Tracer == nil || parentID == "" || len(steps) == 0 {
		return
	}
	s.Tracer.RecordSteps(ctx, parentID, steps)
}
