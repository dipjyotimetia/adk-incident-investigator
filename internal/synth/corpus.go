package synth

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// Corpus is the realistic population: background card traffic with fraud well
// under one percent, plus one sprinkle of each planted pattern.
func Corpus() []Txn {
	var rows []Txn
	for i := range 8000 {
		rows = append(rows, legit(i))
	}
	for _, pattern := range Patterns() {
		for i := range 4 {
			rows = append(rows, fraudRow(pattern, i))
		}
	}
	return rows
}

// FraudRate is the share of rows labelled fraud.
func FraudRate(rows []Txn) float64 {
	if len(rows) == 0 {
		return 0
	}
	n := 0
	for _, row := range rows {
		if row.Fraud {
			n++
		}
	}
	return float64(n) / float64(len(rows))
}

// DriftHours reports the mean hour of planted fraud in the train slice and the holdout slice.
func DriftHours(pattern string) (train, holdout float64) {
	tr, ho := Split(pattern)
	return meanFraudHour(tr), meanFraudHour(ho)
}

func meanFraudHour(rows []Txn) float64 {
	var sum, n int
	for _, row := range rows {
		if row.Pattern != "" && row.Fraud {
			sum += row.Hour
			n++
		}
	}
	if n == 0 {
		return 0
	}
	return float64(sum) / float64(n)
}

// LoadPublicCSV reads a labelled card-fraud CSV without embedding the dataset.
// It accepts the ULB / Worldline columns Time, Amount, and Class (1 = fraud).
// Amount is in major units and is converted to cents. Rows that do not match
// that header are rejected. The caller supplies the file; this package does not
// download it.
func LoadPublicCSV(r io.Reader) ([]Txn, error) {
	cr := csv.NewReader(r)
	cr.FieldsPerRecord = -1
	header, err := cr.Read()
	if err != nil {
		return nil, err
	}
	col := map[string]int{}
	for i, name := range header {
		col[strings.ToLower(strings.TrimSpace(name))] = i
	}
	for _, need := range []string{"time", "amount", "class"} {
		if _, ok := col[need]; !ok {
			return nil, fmt.Errorf("public csv is missing %s", need)
		}
	}
	var rows []Txn
	for n := 0; ; n++ {
		rec, err := cr.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		amount, err := strconv.ParseFloat(rec[col["amount"]], 64)
		if err != nil {
			return nil, fmt.Errorf("row %d amount: %w", n, err)
		}
		class, err := strconv.Atoi(strings.TrimSpace(rec[col["class"]]))
		if err != nil {
			return nil, fmt.Errorf("row %d class: %w", n, err)
		}
		secs, _ := strconv.ParseFloat(rec[col["time"]], 64)
		rows = append(rows, Txn{
			ID:          "public-" + strconv.Itoa(n),
			AmountCents: int(amount * 100),
			Hour:        int(secs/3600) % 24,
			Fraud:       class == 1,
			Channel:     "ecommerce",
			MCC:         "0000",
		})
	}
	return rows, nil
}
