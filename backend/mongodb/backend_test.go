package mongodb

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"github.com/Polign/recall"
	"github.com/Polign/recall/backendtest"
)

// live opens a backend on the server RECALL_MONGODB_URL names, such as
// mongodb://localhost:27017/?directConnection=true, and skips without one.
// Each test gets a database of its own, dropped afterwards.
func live(t *testing.T) *Backend {
	t.Helper()
	url := os.Getenv("RECALL_MONGODB_URL")
	if url == "" {
		t.Skip("set RECALL_MONGODB_URL to run against MongoDB")
	}
	db := fmt.Sprintf("recall_test_%d", time.Now().UnixNano()%1e12)
	b, err := New(Config{URL: url, Database: db})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = b.Database().Drop(ctx)
		b.Close()
	})
	return b
}

// TestConformance runs the shared backend suite, including leases, the
// write fence, watermarks and text search.
func TestConformance(t *testing.T) {
	live(t)
	backendtest.Run(t, func(t *testing.T) recall.Backend { return live(t) })
}

// TestATakeoverCannotSlipBetweenCheckAndWrite pauses a fenced write after
// its lease check, lets the lease lapse, and tries a takeover in that window.
// With transactions the check is a write to the lease document, so the
// takeover waits for the fenced write to commit or abort: it can never
// finish first and then have the old holder's write land after it. The
// standalone case shows the window exists without transactions.
func TestATakeoverCannotSlipBetweenCheckAndWrite(t *testing.T) {
	b := live(t)
	ctx := t.Context()
	txn, err := b.Transactions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	const c = "race_agents"
	v := []float32{1, 0, 0, 0}
	g, err := b.AcquireLease(ctx, c, "a", "pod-a", 100*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	took := make(chan error, 1)
	var tookFirst atomic.Bool
	var once sync.Once
	testHookFencedWrite = func() {
		once.Do(func() {
			time.Sleep(150 * time.Millisecond) // pod-a stalls; its lease lapses
			go func() {
				for {
					_, err := b.AcquireLease(context.Background(), c, "a", "pod-b", time.Minute)
					if !errors.Is(err, recall.ErrLeaseHeld) {
						took <- err
						return
					}
				}
			}()
			select {
			case err := <-took:
				tookFirst.Store(err == nil)
				took <- err
			case <-time.After(time.Second):
			}
		})
	}
	t.Cleanup(func() { testHookFencedWrite = nil })
	werr := b.PutFenced(ctx, c, "zombie", v, map[string]any{"by": "pod-a"}, recall.Fence{Lease: "a", Holder: "pod-a", Epoch: g.Epoch})
	if err := <-took; err != nil {
		t.Fatalf("takeover: %v", err)
	}
	slipped := werr == nil && tookFirst.Load()
	if txn && slipped {
		t.Fatal("the takeover finished between the lease check and the write, and the old holder's write still landed")
	}
	if !txn && !slipped {
		t.Fatalf("standalone: expected the unprotected window to show (write err %v, takeover first %v)", werr, tookFirst.Load())
	}
}

func TestUnavailable(t *testing.T) {
	b, err := New(Config{URL: "mongodb://127.0.0.1:1/recall?serverSelectionTimeoutMS=300&connectTimeoutMS=300"})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if _, _, err := b.List(t.Context(), "c", nil, 1); err == nil || !recall.Unavailable(b, err) {
		t.Errorf("no server = %v, want unavailable", err)
	}
	for _, tc := range []struct {
		err  mongo.CommandError
		want bool
	}{
		{mongo.CommandError{Code: 10107}, true},
		{mongo.CommandError{Code: 91}, true},
		{mongo.CommandError{Code: 189}, true},
		{mongo.CommandError{Code: 112, Labels: []string{"TransientTransactionError"}}, true},
		{mongo.CommandError{Code: 50}, true}, // out of time
		{mongo.CommandError{Code: 18}, false},
		{mongo.CommandError{Code: 13}, false},
		{mongo.CommandError{Code: 9}, false},
	} {
		if err := fmt.Errorf("mongodb: put: %w", tc.err); recall.Unavailable(b, err) != tc.want {
			t.Errorf("code %d %v unavailable = %v, want %v", tc.err.Code, tc.err.Labels, !tc.want, tc.want)
		}
	}
}

// TestNewerFormatIsRefused marks a collection as written in a newer storage
// format and checks that a fresh process refuses it, for reads and writes,
// while a registry document with no format (written before 0.28) reads as
// format 1.
func TestNewerFormatIsRefused(t *testing.T) {
	b := live(t)
	ctx := t.Context()
	v := []float32{1, 0, 0, 0}
	for _, c := range []string{"old", "newer"} {
		if err := b.Put(ctx, c, "e1", v, map[string]any{"n": 1}); err != nil {
			t.Fatal(err)
		}
	}
	reg := b.db.Collection(registryName)
	if _, err := reg.UpdateOne(ctx, bson.D{{Key: "_id", Value: "old"}}, bson.D{{Key: "$unset", Value: bson.D{{Key: "format", Value: ""}}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.UpdateOne(ctx, bson.D{{Key: "_id", Value: "newer"}}, bson.D{{Key: "$set", Value: bson.D{{Key: "format", Value: StorageFormat + 1}}}}); err != nil {
		t.Fatal(err)
	}
	fresh, err := New(Config{Client: b.client, Database: b.db.Name()})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := fresh.Get(ctx, "old", []string{"e1"}); err != nil || len(got) != 1 {
		t.Fatalf("a collection with no format: %v, %d rows", err, len(got))
	}
	if _, err := fresh.Get(ctx, "newer", []string{"e1"}); !errors.Is(err, ErrNewerFormat) {
		t.Fatalf("read of a newer format: %v", err)
	}
	if err := fresh.Put(ctx, "newer", "e2", v, nil); !errors.Is(err, ErrNewerFormat) {
		t.Fatalf("write to a newer format: %v", err)
	}
}

// TestAgentBodyIsNotAFilterField checks that an agent record's body is kept
// only in the stored JSON, while other records keep a field named body as a
// filter field.
func TestAgentBodyIsNotAFilterField(t *testing.T) {
	b := live(t)
	ctx := t.Context()
	v := []float32{1, 0, 0, 0}
	big := strings.Repeat("x", 100_000)
	if err := b.Put(ctx, "c", "agent", v, map[string]any{"recall_agent": "a", "record": "output", "body": big}); err != nil {
		t.Fatal(err)
	}
	if err := b.Put(ctx, "c", "memory", v, map[string]any{"body": "short"}); err != nil {
		t.Fatal(err)
	}
	info, _, err := b.lookup(ctx, "c")
	if err != nil {
		t.Fatal(err)
	}
	pairs := func(id string) map[string]any {
		var e event
		if err := info.coll.FindOne(ctx, bson.D{{Key: "_id", Value: id}}).Decode(&e); err != nil {
			t.Fatal(err)
		}
		m := map[string]any{}
		for _, p := range e.MD {
			m[p.K] = p.V
		}
		return m
	}
	if p := pairs("agent"); p["body"] != nil || p["record"] != "output" {
		t.Fatalf("agent record pairs: %v", p)
	}
	if p := pairs("memory"); p["body"] != "short" {
		t.Fatalf("other record pairs: %v", p)
	}
	got, err := b.Get(ctx, "c", []string{"agent"})
	if err != nil || len(got) != 1 || got[0].Metadata["body"] != big {
		t.Fatalf("the body did not read back whole: %v", err)
	}
	rows, _, err := b.List(ctx, "c", map[string]any{"recall_agent": "a", "record": "output"}, 10)
	if err != nil || len(rows) != 1 {
		t.Fatalf("filter on the agent's other fields: %v, %d rows", err, len(rows))
	}
}

// TestWriteAndRevisionCommitTogether fails a write after its event and its
// revision are written but before the transaction commits, standing in for
// a crash. Neither may show: a reader that caches by watermark must never
// see new data behind an unmoved revision, or old data behind a moved one.
func TestWriteAndRevisionCommitTogether(t *testing.T) {
	b := live(t)
	ctx := t.Context()
	txn, err := b.Transactions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !txn {
		t.Skip("a standalone server has no transactions")
	}
	v := []float32{1, 0, 0, 0}
	if err := b.Put(ctx, "c", "e1", v, nil); err != nil {
		t.Fatal(err)
	}
	before, err := b.Watermark(ctx, "c")
	if err != nil {
		t.Fatal(err)
	}
	crash := errors.New("crash")
	testHookAfterWrite = func() error { return crash }
	t.Cleanup(func() { testHookAfterWrite = nil })
	if err := b.Put(ctx, "c", "e2", v, nil); !errors.Is(err, crash) {
		t.Fatalf("put: %v", err)
	}
	testHookAfterWrite = nil
	after, err := b.Watermark(ctx, "c")
	if err != nil {
		t.Fatal(err)
	}
	got, err := b.Get(ctx, "c", []string{"e2"})
	if err != nil {
		t.Fatal(err)
	}
	if after != before || len(got) != 0 {
		t.Fatalf("a failed write left watermark %s (was %s) and %d events", after, before, len(got))
	}
}
