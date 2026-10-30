package store

import (
	"errors"
	"strings"
	"testing"

	"github.com/go-sql-driver/mysql"
)

func TestMapChannelInsertErrHidesDuplicate(t *testing.T) {
	raw := &mysql.MySQLError{Number: 1062, Message: "Duplicate entry 'deepseek' for key 'uk_channel_provider'"}
	err := mapChannelInsertErr(raw, "deepseek")
	if !errors.Is(err, ErrProviderExists) {
		t.Fatalf("got %v", err)
	}
	if strings.Contains(err.Error(), "Duplicate") || strings.Contains(err.Error(), "1062") {
		t.Fatalf("database error leaked: %v", err)
	}
	if errors.Is(mapChannelInsertErr(raw, ""), ErrProviderExists) {
		t.Fatal("custom channel insert must keep the original error")
	}
}
