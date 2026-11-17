//go:build integration || soak

package store

import (
	"context"
	"testing"
	"time"
)

// firstCollectionWriterWait is shared by the integration smoke test and the soak test.
func firstCollectionWriterWait(t *testing.T, rows int) {
	t.Helper()
	s, err := Open(t.TempDir(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if _, err := s.wdb.ExecContext(context.Background(), `INSERT INTO records(file_id,gen,off,item,len,source,type,parser_version,session,time_ns)
		WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<?)
		SELECT 1,1,i,0,10,'s','t',1,'sess'||(i%50),i FROM n`, rows); err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	done := make(chan struct{})
	var worst time.Duration
	var failures int
	go func() {
		defer close(done)
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			t0 := time.Now()
			_, err := s.wdb.ExecContext(context.Background(), `INSERT INTO meta(key,value) VALUES('probe',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, i)
			if err != nil {
				failures++
			}
			if d := time.Since(t0); d > worst {
				worst = d
			}
			time.Sleep(time.Millisecond)
		}
	}()
	_, cerr := s.CollectStats(context.Background(), 0, time.Now())
	close(stop)
	<-done
	if cerr != nil {
		t.Fatal(cerr)
	}
	if failures != 0 {
		t.Fatalf("%d writes failed during the collection", failures)
	}
	if worst > statsStepTimeout+time.Second {
		t.Fatalf("longest write wait %v, want well under the busy_timeout", worst)
	}
}
