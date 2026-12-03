package supervisor

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-assistants/internal/config"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-assistants/internal/quota"
)

// fakeQuota answers every read with fn's result and records the arguments.
type fakeQuota struct {
	fn    func(n int) (map[string]quota.Tokens, error)
	n     int
	dirs  []string
	since []time.Time
}

func (f *fakeQuota) Totals(_ context.Context, dir string, since time.Time) (map[string]quota.Tokens, error) {
	f.n++
	f.dirs, f.since = append(f.dirs, dir), append(f.since, since)
	return f.fn(f.n)
}

func tokensQuota(limit int64) *config.Quota {
	return &config.Quota{Tokens: limit, Window: time.Hour, Points: config.Points{Nudge: 0.8, Interrupt: 0.95, Kill: 1.0}}
}

func TestQuotaMeterNudgesAtItsPoint(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, exampleA)
		h.a(exampleA).Quota = tokensQuota(1000)
		h.w.usage = usageTokens(1000) // context far below its 200000 limit
		fq := &fakeQuota{fn: func(int) (map[string]quota.Tokens, error) {
			return map[string]quota.Tokens{"claude-sonnet-5-5": {Input: 100, Output: 300, CacheCreation: 200, CacheRead: 250}}, nil
		}}
		h.quota = fq
		h.start()
		defer h.stop()
		// The quota is read after the step of the first pass that sees the
		// session (1m), so its meter first drives the step of the next (2m).
		h.until(150 * time.Second)

		st := h.statusOf(exampleA)
		if st.Rung != "nudge" || st.QuotaFraction != 0.85 || st.QuotaDetail != "850 of 1000 tokens in 1h0m0s" {
			t.Errorf("rung %q quota %v %q, want nudge at 0.85 with its detail", st.Rung, st.QuotaFraction, st.QuotaDetail)
		}
		wantReason := NudgeText("quota at 85% (850 of 1000 tokens in 1h0m0s)", h.t0.Add(2*time.Minute+5*time.Minute), h.loc)
		if subs := h.w.callsOf("submit", exampleA); len(subs) != 1 || subs[0].text != wantReason {
			t.Errorf("submits = %+v, want one nudge %q", subs, wantReason)
		}
		if want := h.a(exampleA).Cwd; fq.dirs[0] != want {
			t.Errorf("queried dir %q, want the assistant's cwd %q", fq.dirs[0], want)
		}
		if got := fq.since[0].Add(time.Hour); !got.Equal(h.t0.Add(time.Minute)) {
			t.Errorf("window starts %v, want one hour before the first tick", fq.since[0])
		}
	})
}

func TestQuotaFailureSkipsTheMeterAndLogsOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, exampleA)
		h.a(exampleA).Quota = tokensQuota(1000)
		h.w.usage = usageTokens(1000)
		h.quota = &fakeQuota{fn: func(int) (map[string]quota.Tokens, error) { return nil, errors.New("recorder: down") }}
		h.start()
		defer h.stop()
		h.until(4 * time.Minute)

		if st := h.statusOf(exampleA); st.Rung != "" && st.Rung != "none" {
			t.Errorf("rung %q, want none: a failed quota read must not move the ladder", st.Rung)
		}
		if n := len(h.eventsFor("quota_failed", exampleA)); n != 1 {
			t.Errorf("quota_failed events = %d, want 1 (logged once while the error stays the same)", n)
		}
	})
}

// The quota is read every quota_interval and the last reading stands in between;
// a failed attempt still counts as an attempt, so a hung recorder is asked once
// per interval; the cached figure is dropped once twice the interval has passed
// since the last SUCCESSFUL read.
func TestCachedQuotaDroppedTwoIntervalsAfterLastSuccess(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, exampleA)
		h.a(exampleA).Quota = tokensQuota(1000)
		h.w.usage = usageTokens(1000)
		fq := &fakeQuota{fn: func(n int) (map[string]quota.Tokens, error) {
			if n == 1 {
				return map[string]quota.Tokens{"claude-sonnet-5-5": {Input: 500}}, nil // 0.5: below the nudge
			}
			return nil, errors.New("recorder: down")
		}}
		h.quota = fq
		h.start()
		defer h.stop()

		// The first read is after the step of the pass at 1m; then one attempt per
		// 5m: 6m, 11m. The reading of 1m is dropped at 1m + 2 x 5m = 11m.
		h.until(10 * time.Minute)
		if st := h.statusOf(exampleA); st.QuotaFraction != 0.5 {
			t.Errorf("quota fraction at 10m = %v, want the cached 0.5 (one pass before the drop)", st.QuotaFraction)
		}
		h.until(11 * time.Minute)
		if st := h.statusOf(exampleA); st.QuotaFraction != 0 {
			t.Errorf("quota fraction at 11m = %v, want it dropped two intervals after the last success", st.QuotaFraction)
		}
		if fq.n != 3 {
			t.Errorf("quota reads by 11m = %d, want 3 (1m, 6m, 11m: a failed attempt counts)", fq.n)
		}
	})
}

func TestNoQuotaMeansNoRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, exampleA)
		h.w.usage = usageTokens(1000)
		fq := &fakeQuota{fn: func(int) (map[string]quota.Tokens, error) { return nil, nil }}
		h.quota = fq
		h.start()
		defer h.stop()
		h.until(3 * time.Minute)
		if fq.n != 0 {
			t.Errorf("quota reads = %d, want 0 for an assistant without a quota", fq.n)
		}
	})
}
