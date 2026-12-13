package alert

import "testing"

func TestParse(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		want    Intake
		wantErr bool
	}{
		{
			name: "alertmanager webhook",
			body: `{"receiver":"investigator","status":"firing","alerts":[{"status":"firing","labels":{"alertname":"SettlementDLQDepth","service":"settlement","severity":"page"},"annotations":{"summary":"DLQ is non-empty"},"fingerprint":"abc"}]}`,
			want: Intake{Alertname: "SettlementDLQDepth", Service: "settlement", Severity: "page", Summary: "DLQ is non-empty", IncidentID: "abc", Status: "firing"},
		},
		{
			name:    "empty body",
			body:    "   ",
			wantErr: true,
		},
		{
			name:    "bad json",
			body:    "{",
			wantErr: true,
		},
		{
			name: "intake passthrough",
			body: `{"alertname":"X","service":"payments","summary":"manual","incident_id":"inc-1"}`,
			want: Intake{Alertname: "X", Service: "payments", Summary: "manual", IncidentID: "inc-1"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Parse([]byte(tt.body))
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected error")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.Alertname != tt.want.Alertname || got.Service != tt.want.Service || got.IncidentID != tt.want.IncidentID || got.Summary != tt.want.Summary {
				t.Fatalf("got %+v want %+v", got, tt.want)
			}
		})
	}
}
