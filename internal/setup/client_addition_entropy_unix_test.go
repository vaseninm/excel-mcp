//go:build darwin || linux

package setup

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

type additionEntropyReader struct {
	source io.Reader
	after  func()
}

func (reader *additionEntropyReader) Read(destination []byte) (int, error) {
	n, err := reader.source.Read(destination)
	if n > 0 && reader.after != nil {
		after := reader.after
		reader.after = nil
		after()
	}
	return n, err
}

func TestAdditionalClientsApprovalInvalidatedDuringEffectIDRead(t *testing.T) {
	for _, client := range []Client{ClientCodex, ClientClaudeDesktop, ClientClaudeCode} {
		for _, invalidation := range []string{"cancelled", "expired"} {
			t.Run(string(client)+"/"+invalidation, func(t *testing.T) {
				environment, request, _, snapshot, clock := additionFixture(t)
				request.Clients = []Client{client}
				approval := approvalForAddition(t, environment, request, clock)
				target := approval.preview.Discovery.Clients[0].ConfigPath
				if _, err := os.Stat(filepath.Dir(target)); err != nil {
					t.Fatalf("fixture must have an existing client directory: %v", err)
				}

				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				baseClock := clock
				currentTime := time.Time{}
				clock = func() time.Time {
					if !currentTime.IsZero() {
						return currentTime
					}
					return baseClock()
				}
				reader := &additionEntropyReader{
					source: distinctAdditionRandom(),
					after: func() {
						switch invalidation {
						case "cancelled":
							cancel()
						case "expired":
							currentTime = approval.preview.Plan.ExpiresAt
						}
					},
				}

				state, err := OpenPrivateState(environment.Platform, nil, false)
				if err != nil {
					t.Fatal(err)
				}
				defer state.Close()
				result, err := ApplyApprovedAdditionalClients(ctx, state, approval, clock, reader)
				if !errors.Is(err, ErrSetupApproval) {
					t.Fatalf("invalidated approval accepted; result=%+v err=%v", result, err)
				}
				if len(result.Changed) != 0 || result.OwnershipPending || result.DirectoryPending {
					t.Fatalf("invalidated approval reported effects: %+v", result)
				}
				if _, err := os.Lstat(target); !os.IsNotExist(err) {
					t.Fatalf("selected config exists after refusal: %v", err)
				}
				actual, err := state.Load()
				if err != nil || !reflect.DeepEqual(actual, snapshot) {
					t.Fatalf("private state changed: err=%v", err)
				}
				journal, _ := NewPrivateFileEffectJournal(state)
				if _, err := journal.Load(); !errors.Is(err, ErrStateMissing) {
					t.Fatalf("expected no effect journal, got %v", err)
				}
				backupRoot := filepath.Join(snapshot.Runtime.StateDir, "backups", "clients")
				if _, err := os.Lstat(backupRoot); !os.IsNotExist(err) {
					t.Fatalf("client backup directory exists after refusal: %v", err)
				}
			})
		}
	}
}
