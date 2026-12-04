package main

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"omnihub/pipelines/db"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type discoveryFailureDB struct {
	db.DBTX
	discoveries []string
	events      []string
	messages    []string
}

func (d *discoveryFailureDB) Query(_ context.Context, sql string, _ ...any) (pgx.Rows, error) {
	name, _, _ := strings.Cut(strings.TrimPrefix(sql, "-- name: "), " ")
	d.discoveries = append(d.discoveries, name)
	return nil, errors.New(`database report containing "test credential details"`)
}

func (d *discoveryFailureDB) Exec(_ context.Context, _ string, args ...any) (pgconn.CommandTag, error) {
	var payload struct{ Message string }
	if err := json.Unmarshal(args[2].([]byte), &payload); err != nil {
		return pgconn.CommandTag{}, err
	}
	d.events = append(d.events, args[0].(string))
	d.messages = append(d.messages, payload.Message)
	return pgconn.CommandTag{}, nil
}

func TestPollAtmotubesContinuesAfterDiscoveryFailure(t *testing.T) {
	backend := &discoveryFailureDB{}
	pollAtmotubes(t.Context(), db.New(backend), nil)
	if len(backend.discoveries) != 2 || !slices.Contains(backend.discoveries, "ListAtmotubes") || !slices.Contains(backend.discoveries, "ListAtmotubePRO2") {
		t.Fatalf("expected both device discovery calls, got %v", backend.discoveries)
	}
	if want := []string{"EXECUTION_STARTED", "DB_ERROR", "DB_ERROR", "EXECUTION_ENDED"}; !slices.Equal(backend.events, want) {
		t.Fatalf("events = %v, want %v", backend.events, want)
	}
	for _, message := range backend.messages {
		if strings.Contains(message, "test credential details") {
			t.Fatal("discovery log exposed raw database error details")
		}
	}
}
