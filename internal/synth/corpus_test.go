package synth

import (
	"strings"
	"testing"
)

func TestCorpusIsImbalancedAndNoisy(t *testing.T) {
	rows := Corpus()
	if FraudRate(rows) >= 0.01 {
		t.Fatalf("fraud rate %v", FraudRate(rows))
	}
	var noisy, hours int
	seenMCC := map[string]bool{}
	for _, row := range rows {
		if row.LabelNoise {
			noisy++
		}
		if row.MCC != "" {
			seenMCC[row.MCC] = true
		}
		if row.Hour != 0 {
			hours++
		}
	}
	if noisy == 0 || len(seenMCC) < 3 || hours == 0 {
		t.Fatalf("noisy=%d mcc=%d hours=%d", noisy, len(seenMCC), hours)
	}
	train, hold := DriftHours("visa_new_device")
	if train == hold {
		t.Fatalf("no concept drift: train %v holdout %v", train, hold)
	}
}

func TestPublicCSV(t *testing.T) {
	in := "Time,Amount,Class\n10,12.50,0\n4000,1.00,1\n"
	rows, err := LoadPublicCSV(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || !rows[1].Fraud || rows[0].AmountCents != 1250 {
		t.Fatalf("%+v", rows)
	}
	if _, err := LoadPublicCSV(strings.NewReader("a,b\n1,2\n")); err == nil {
		t.Fatal("expected a header error")
	}
}
