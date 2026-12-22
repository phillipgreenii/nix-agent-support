package serve

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-issue-jira/internal/origin"
)

// refreshRecorder is a refresh func whose answers are scripted and whose calls
// (with their elapsed time) are recorded.
type refreshRecorder struct {
	mu      sync.Mutex
	start   time.Time
	answers []error
	at      []time.Duration
	logged  []string
}

func (r *refreshRecorder) refresh(context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.at = append(r.at, time.Since(r.start))
	var err error
	if len(r.answers) > 0 {
		err, r.answers = r.answers[0], r.answers[1:]
	}
	return err
}

func (r *refreshRecorder) log(change string, _ ...any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.logged = append(r.logged, change)
}

func (r *refreshRecorder) snapshot() ([]time.Duration, []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]time.Duration(nil), r.at...), append([]string(nil), r.logged...)
}

// TestLinkTypesRefresh_RunsAfterTheStartDelayThenDaily covers the success
// cadence: one round after the start delay, the next a day later.
func TestLinkTypesRefresh_RunsAfterTheStartDelayThenDaily(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		r := &refreshRecorder{start: time.Now()}
		done := make(chan struct{})
		go func() { runLinkTypesRefresh(ctx, LinkTypesStartDelay, r.refresh, r.log, nil); close(done) }()

		time.Sleep(LinkTypesStartDelay - time.Second)
		synctest.Wait()
		if at, _ := r.snapshot(); len(at) != 0 {
			t.Fatalf("refreshed before the start delay: %v", at)
		}
		time.Sleep(time.Second + LinkTypesInterval)
		synctest.Wait()
		at, logged := r.snapshot()
		want := []time.Duration{LinkTypesStartDelay, LinkTypesStartDelay + LinkTypesInterval}
		if len(at) != 2 || at[0] != want[0] || at[1] != want[1] {
			t.Fatalf("rounds at %v, want %v", at, want)
		}
		if len(logged) != 2 || logged[0] != changeLinkTypesRefreshed {
			t.Fatalf("logged %v", logged)
		}
		cancel()
		<-done
	})
}

// TestLinkTypesRefresh_AFailedRoundRetriesOnTheBackoff covers a failing start
// fetch (an outage, then a degraded guard's refusal): each failed round is
// retried an hour later, never stops the loop, and a success returns to the
// daily cadence.
func TestLinkTypesRefresh_AFailedRoundRetriesOnTheBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		r := &refreshRecorder{start: time.Now(), answers: []error{
			errors.New("pjira link-types: exit status 1: unknown command"),
			&origin.CallError{Kind: origin.KindUnauthenticated, Err: origin.ErrTokenDegraded},
			nil,
		}}
		var rounds []error
		var mu sync.Mutex
		onRound := func(err error) { mu.Lock(); rounds = append(rounds, err); mu.Unlock() }
		done := make(chan struct{})
		go func() { runLinkTypesRefresh(ctx, time.Millisecond, r.refresh, r.log, onRound); close(done) }()

		time.Sleep(time.Millisecond + 2*LinkTypesBackoff + LinkTypesInterval - time.Second)
		synctest.Wait()
		at, logged := r.snapshot()
		want := []time.Duration{time.Millisecond, time.Millisecond + LinkTypesBackoff, time.Millisecond + 2*LinkTypesBackoff}
		if len(at) != 3 || at[0] != want[0] || at[1] != want[1] || at[2] != want[2] {
			t.Fatalf("rounds at %v, want %v (and no daily round yet)", at, want)
		}
		wantLog := []string{changeLinkTypesFailed, changeLinkTypesSkipped, changeLinkTypesRefreshed}
		if len(logged) != 3 || logged[0] != wantLog[0] || logged[1] != wantLog[1] || logged[2] != wantLog[2] {
			t.Fatalf("logged %v, want %v", logged, wantLog)
		}
		mu.Lock()
		if len(rounds) != 3 || rounds[0] == nil || rounds[1] == nil || rounds[2] != nil {
			t.Fatalf("onRound saw %v", rounds)
		}
		mu.Unlock()
		cancel()
		<-done
	})
}
