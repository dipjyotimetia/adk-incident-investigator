package alert

import "testing"

func TestParseAlertmanager(t *testing.T) {
	body := []byte(`{"receiver":"investigator","status":"firing","alerts":[{"status":"firing","labels":{"alertname":"SettlementDLQDepth","service":"settlement","severity":"page"},"annotations":{"summary":"DLQ is non-empty"},"fingerprint":"abc"}]}`)
	in, err := Parse(body)
	if err != nil {
		t.Fatal(err)
	}
	if in.Alertname != "SettlementDLQDepth" || in.Service != "settlement" || in.IncidentID != "abc" {
		t.Fatalf("%+v", in)
	}
}
