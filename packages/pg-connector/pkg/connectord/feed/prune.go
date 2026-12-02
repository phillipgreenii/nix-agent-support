package feed

import "context"

// Prune applies change_log_retention to the log and consumer_stale_after to the
// consumer table: it deletes the rows older than Retention and the cursors unseen
// for ConsumerStaleAfter, and returns how many of each. A cursor whose position
// fell out of retention is NOT deleted here: it stays until it is polled and
// answered cursor_expired:.
func (f *Feed) Prune(ctx context.Context) (rows, keys int64, err error) {
	now := f.cfg.Clock.Now()
	if rows, err = f.cfg.Store.PruneChangesBefore(ctx, now.Add(-f.cfg.Retention)); err != nil {
		return 0, 0, err
	}
	if rows > 0 {
		f.pruneGen.Add(1)
	}
	if keys, err = f.cfg.Store.DeleteConsumersSeenBefore(ctx, now.Add(-f.cfg.ConsumerStaleAfter)); err != nil {
		return rows, 0, err
	}
	if keys > 0 {
		if err := f.dropStaleHanded(ctx); err != nil {
			return rows, keys, err
		}
	}
	return rows, keys, nil
}

// dropStaleHanded forgets the redelivery bookkeeping of cursors that no longer
// exist.
func (f *Feed) dropStaleHanded(ctx context.Context) error {
	stored, err := f.cfg.Store.ListConsumers(ctx)
	if err != nil {
		return err
	}
	live := make(map[string]bool, len(stored))
	for _, c := range stored {
		live[c.Consumer] = true
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for k := range f.handed {
		if !live[k] {
			delete(f.handed, k)
		}
	}
	return nil
}
