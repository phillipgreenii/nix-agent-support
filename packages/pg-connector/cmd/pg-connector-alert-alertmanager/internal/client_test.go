package internal

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestHTTPClient_Alerts(t *testing.T) {
	var gotPath, gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotQuery = r.URL.Path, r.URL.RawQuery
		_, _ = w.Write([]byte(`[{"fingerprint":"f","labels":{"a":"b"},"startsAt":"2026-10-01T10:00:00Z","status":{"state":"suppressed","inhibitedBy":["x"],"silencedBy":[]}}]`))
	}))
	defer srv.Close()
	alerts, err := NewHTTPClient().Alerts(context.Background(), srv.URL+"/")
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != "/api/v2/alerts" || !strings.Contains(gotQuery, "silenced=true") || !strings.Contains(gotQuery, "inhibited=true") {
		t.Fatalf("path = %q query = %q", gotPath, gotQuery)
	}
	if len(alerts) != 1 || alerts[0].Status.State != "suppressed" || alerts[0].Status.InhibitedBy[0] != "x" {
		t.Fatalf("alerts = %+v", alerts)
	}
}

func TestHTTPClient_AlertsFailures(t *testing.T) {
	for name, h := range map[string]http.HandlerFunc{
		"http error": func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(500) },
		"malformed":  func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{`)) },
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(h)
			defer srv.Close()
			if _, err := NewHTTPClient().Alerts(context.Background(), srv.URL); err == nil {
				t.Fatal("want error")
			}
		})
	}
	if _, err := NewHTTPClient().Alerts(context.Background(), "http://127.0.0.1:1"); err == nil {
		t.Fatal("unreachable: want error")
	}
	if _, err := NewHTTPClient().Alerts(context.Background(), "http://bad host"); err == nil {
		t.Fatal("bad url: want error")
	}
}

func TestHTTPClient_Query(t *testing.T) {
	var gotQuery, gotTime string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery, gotTime = r.URL.Query().Get("query"), r.URL.Query().Get("time")
		_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"matrix","result":[{"metric":{"alertname":"A"},"values":[[1790816400,"1"],[1790816430.5,"1"]]}]}}`))
	}))
	defer srv.Close()
	at := time.Unix(1790900000, 0)
	series, err := NewHTTPClient().Query(context.Background(), srv.URL, firingQuery, at)
	if err != nil {
		t.Fatal(err)
	}
	if gotQuery != firingQuery || gotTime != "1790900000" {
		t.Fatalf("query = %q time = %q", gotQuery, gotTime)
	}
	samples, err := decodeSamples(series[0], false)
	if err != nil || len(samples) != 2 || samples[1].at.Nanosecond() != 500000000 {
		t.Fatalf("samples = %+v err = %v", samples, err)
	}
}

func TestHTTPClient_QueryFailures(t *testing.T) {
	for name, body := range map[string]string{
		"status error": `{"status":"error","error":"bad"}`,
		"vector type":  `{"status":"success","data":{"resultType":"vector","result":[]}}`,
		"malformed":    `nope`,
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(body)) }))
			defer srv.Close()
			if _, err := NewHTTPClient().Query(context.Background(), srv.URL, "q", time.Now()); err == nil {
				t.Fatal("want error")
			}
		})
	}
}
