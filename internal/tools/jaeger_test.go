package tools

import (
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestJaegerTraceURLUsesV3(t *testing.T) {
	raw := JaegerTraceURL("http://jaeger:16686/", "", "15m")
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if u.Path != "/api/v3/traces" {
		t.Fatalf("path %s", u.Path)
	}
	if u.Query().Get("query.service_name") != "settlement" {
		t.Fatalf("service %s", u.Query().Get("query.service_name"))
	}
	min, err := time.Parse(time.RFC3339, u.Query().Get("query.start_time_min"))
	if err != nil {
		t.Fatal(err)
	}
	max, err := time.Parse(time.RFC3339, u.Query().Get("query.start_time_max"))
	if err != nil {
		t.Fatal(err)
	}
	if !max.After(min) || max.Sub(min) < 14*time.Minute {
		t.Fatalf("window %s .. %s", min, max)
	}
	if strings.Contains(raw, "/api/traces?") {
		t.Fatalf("still using the v1 route: %s", raw)
	}
}
