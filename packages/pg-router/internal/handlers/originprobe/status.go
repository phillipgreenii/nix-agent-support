package originprobe

import (
	"fmt"
	"io"
	"text/tabwriter"
	"time"
)

// WriteStatus lists every watched origin, one line each, in configured order:
// key, class, gated, ignored, since, consecutive failures, last error tail.
// An origin never probed shows class "unchecked". It reads state files only
// and never probes.
func (p *Prober) WriteStatus(w io.Writer) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "KEY\tCLASS\tGATED\tIGNORED\tSINCE\tFAILURES\tLAST_ERROR")
	k := p.cfg.FailureThreshold
	if k < 1 {
		k = 1
	}
	for _, o := range p.cfg.Origins {
		class, since, failures, lastErr := Unchecked, "-", 0, "-"
		if st, ok := p.LoadState(o.Key); ok {
			class = string(st.Class)
			since = st.Since.UTC().Format(time.RFC3339)
			failures = st.ConsecutiveFailures
			if st.LastError != "" {
				lastErr = st.LastError
			}
		}
		fmt.Fprintf(tw, "%s\t%s\t%t\t%t\t%s\t%d\t%s\n", o.Key, class, failures >= k, p.Disabled(o.Key), since, failures, lastErr)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	// A session-reported git-auth hold has its own lines, only for an origin
	// that has a record, so a deployment with none prints the table alone.
	for _, o := range p.cfg.Origins {
		h, ok := p.LoadHold(o.Key)
		if !ok {
			continue
		}
		fmt.Fprintf(w, "HOLD %s level=%d active=%t until=%s evidence=%s (lift: origin clear-hold %s)\n",
			o.Key, h.Level, p.Now().Before(h.Until), h.Until.UTC().Format(time.RFC3339), h.Evidence, o.Key)
	}
	return nil
}
