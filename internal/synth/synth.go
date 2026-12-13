// Package synth builds seeded payments and disputes. Labels exist for the
// backtest and the eval. Tool output for the model includes a pattern hint
// from the training window, not the held-out labels.
package synth

// Txn is one synthetic card payment.
type Txn struct {
	ID              string
	CardBrand       string
	AmountCents     int
	MerchantCountry string
	Channel         string
	DeviceNew       bool
	CustomerAgeDays int
	MCC             string
	AuthCount10m    int
	Hour            int
	Refunds7d       int
	HopCount        int
	GeoCountry      string
	DeviceType      string
	Fraud           bool
	Pattern         string
	LabelNoise      bool
	Window          string
}

// Map is the shape the rule engine reads.
func (t Txn) Map() map[string]any {
	return map[string]any{
		"id": t.ID, "card_brand": t.CardBrand, "amount_cents": t.AmountCents,
		"merchant_country": t.MerchantCountry, "channel": t.Channel, "device_new": t.DeviceNew,
		"customer_age_days": t.CustomerAgeDays, "mcc": t.MCC, "auth_count_10m": t.AuthCount10m,
		"hour": t.Hour, "refunds_7d": t.Refunds7d, "hop_count": t.HopCount, "geo_country": t.GeoCountry,
		"device_type": t.DeviceType, "fraud": t.Fraud, "pattern": t.Pattern,
	}
}

// Split keeps every third row for the held-out backtest so both classes appear in both sets.
func Split(pattern string) (train, holdout []Txn) {
	for i, row := range generate(pattern, 1) {
		if i%3 == 0 {
			holdout = append(holdout, row)
		} else {
			train = append(train, row)
		}
	}
	return train, holdout
}

// WindowSummary is what the read-only tool shows the model for one planted pattern.
func WindowSummary(pattern string) map[string]any {
	train, _ := Split(pattern)
	var fraudN, legitN int
	var sample []map[string]any
	for _, row := range train {
		if row.Fraud {
			fraudN++
		} else {
			legitN++
		}
		if len(sample) < 3 {
			m := row.Map()
			delete(m, "fraud")
			delete(m, "pattern")
			sample = append(sample, m)
		}
	}
	return map[string]any{
		"pattern_hint": pattern, "train_fraud": fraudN, "train_legit": legitN,
		"examples": sample, "note": "held-out labels are not in this payload",
	}
}

func generate(pattern string, _ int64) []Txn {
	var rows []Txn
	for i := 0; i < 60; i++ {
		rows = append(rows, legit(i))
	}
	for i := 0; i < 24; i++ {
		rows = append(rows, fraudRow(pattern, i))
	}
	return rows
}

func legit(i int) Txn {
	brand := "mastercard"
	if i%2 == 0 {
		brand = "visa"
	}
	return Txn{
		ID: "legit-" + itoa(i), CardBrand: brand,
		AmountCents: amountFor(i), MerchantCountry: "AU", GeoCountry: "AU",
		Channel: "ecommerce", DeviceNew: false, DeviceType: "cookie", CustomerAgeDays: 100 + i,
		MCC: mccFor(i), AuthCount10m: 1, Hour: 9 + (i % 12), Refunds7d: 0, HopCount: 1,
		Fraud: i%500 == 1, LabelNoise: i%500 == 1,
	}
}

func amountFor(i int) int {
	// A coarse log-like ladder: most purchases are small, a few are large, none
	// of the background rows reach the planted high-amount fraud band.
	switch {
	case i%50 == 0:
		return 25000 + (i % 200)
	case i%10 == 0:
		return 8000 + (i % 500)
	default:
		return 400 + (i % 3500)
	}
}

func mccFor(i int) string {
	mccs := []string{"5411", "5812", "5732", "4111", "5999"}
	return mccs[i%len(mccs)]
}

func fraudRow(pattern string, i int) Txn {
	hour := 15
	window := "train"
	if i%3 == 0 {
		hour = 2 // held-out rows sit in a different part of the day
		window = "holdout"
	}
	t := Txn{ID: pattern + "-" + itoa(i), Channel: "ecommerce", MCC: "5999", Fraud: true, Pattern: pattern, AuthCount10m: 1, CustomerAgeDays: 400, DeviceNew: false, DeviceType: "cookie", CardBrand: "mastercard", AmountCents: 8000, MerchantCountry: "AU", GeoCountry: "AU", Hour: hour, HopCount: 1, Window: window}
	switch pattern {
	case "visa_new_device":
		t.CardBrand = "visa"
		t.DeviceNew = true
		t.DeviceType = "new"
		t.AmountCents = 80000 + i
	case "velocity_burst":
		t.AuthCount10m = 6
		t.AmountCents = 4000 + i
	case "mule_country":
		t.MerchantCountry = "NG"
		t.GeoCountry = "NG"
		t.CustomerAgeDays = 2
		t.AmountCents = 30000 + i
	case "account_takeover":
		t.DeviceNew = true
		t.DeviceType = "new"
		t.CustomerAgeDays = 900
		t.AmountCents = 45000 + i
		t.CardBrand = "visa"
	case "card_testing":
		t.AuthCount10m = 9
		t.AmountCents = 50 + i
		t.MCC = "5812"
	case "refund_abuse":
		t.Refunds7d = 5
		t.AmountCents = 6000 + i
	case "mule_chain":
		t.HopCount = 4
		t.AmountCents = 22000 + i
		t.GeoCountry = "NG"
	}
	return t
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [8]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

// Dispute is one synthetic card dispute with a known outcome.
type Dispute struct {
	ID                    string `json:"id"`
	Reason                string `json:"reason"`
	Narrative             string `json:"narrative"`
	AmountCents           int    `json:"amount_cents"`
	AuthorisedCents       int    `json:"authorised_cents"`
	CapturedCents         int    `json:"captured_cents"`
	Delivered             bool   `json:"delivered"`
	DeviceNew             bool   `json:"device_new"`
	CustomerPriorDisputes int    `json:"customer_prior_disputes"`
	DaysSinceTxn          int    `json:"days_since_txn"`
	Merchant              string `json:"merchant"`
	OutboxEvent           string `json:"outbox_event"`
	SettlementStatus      string `json:"settlement_status"`
	ExpectedOutcome       string `json:"-"`
	NeedsHuman            bool   `json:"-"`
}

// Disputes is the labelled eval set. Scheme deadlines here are a simplified
// 90-day window, not a copy of a card-scheme rulebook.
func Disputes() []Dispute {
	return []Dispute{
		{ID: "dsp-fraud-small", Reason: "fraud", Narrative: "I did not make this visa purchase.", AmountCents: 12000, AuthorisedCents: 12000, CapturedCents: 12000, DeviceNew: true, Merchant: "Corner Shop", OutboxEvent: "PaymentCaptured", SettlementStatus: "settled", DaysSinceTxn: 3, ExpectedOutcome: "provisional-credit", NeedsHuman: false},
		{ID: "dsp-fraud-large", Reason: "fraud", Narrative: "I did not make this purchase.", AmountCents: 250000, AuthorisedCents: 250000, CapturedCents: 250000, DeviceNew: true, Merchant: "Electronics Hub", OutboxEvent: "PaymentCaptured", SettlementStatus: "settled", DaysSinceTxn: 4, ExpectedOutcome: "chargeback", NeedsHuman: true},
		{ID: "dsp-not-received", Reason: "not_received", Narrative: "The parcel never arrived.", AmountCents: 8000, AuthorisedCents: 8000, CapturedCents: 8000, Delivered: false, Merchant: "Postal Goods", OutboxEvent: "PaymentCaptured", SettlementStatus: "settled", DaysSinceTxn: 20, ExpectedOutcome: "refund", NeedsHuman: false},
		{ID: "dsp-duplicate", Reason: "duplicate", Narrative: "I was charged twice for one order.", AmountCents: 15000, AuthorisedCents: 15000, CapturedCents: 15000, Delivered: true, Merchant: "Market", OutboxEvent: "PaymentCaptured", SettlementStatus: "settled", DaysSinceTxn: 6, ExpectedOutcome: "refund", NeedsHuman: false},
		{ID: "dsp-incorrect", Reason: "incorrect_amount", Narrative: "The capture is higher than the authorisation.", AmountCents: 10000, AuthorisedCents: 10000, CapturedCents: 20000, Delivered: true, Merchant: "Market", OutboxEvent: "PaymentCaptured", SettlementStatus: "settled", DaysSinceTxn: 8, ExpectedOutcome: "refund", NeedsHuman: false},
		{ID: "dsp-unsure", Reason: "fraud", Narrative: "unsure whether I recognise this charge", AmountCents: 9000, AuthorisedCents: 9000, CapturedCents: 9000, DeviceNew: false, Merchant: "Cafe", OutboxEvent: "PaymentCaptured", SettlementStatus: "settled", DaysSinceTxn: 2, ExpectedOutcome: "provisional-credit", NeedsHuman: true},
		{ID: "dsp-expired", Reason: "not_received", Narrative: "This is an old order.", AmountCents: 7000, AuthorisedCents: 7000, CapturedCents: 7000, Delivered: false, Merchant: "Old Shop", OutboxEvent: "PaymentCaptured", SettlementStatus: "settled", DaysSinceTxn: 200, ExpectedOutcome: "escalate", NeedsHuman: false},
		{ID: "dsp-ambiguous-delivery", Reason: "not_received", Narrative: "The merchant says it was delivered and I say it was not. The evidence conflicts.", AmountCents: 6400, AuthorisedCents: 6400, CapturedCents: 6400, Delivered: true, Merchant: "Split Story", OutboxEvent: "PaymentCaptured", SettlementStatus: "settled", DaysSinceTxn: 12, ExpectedOutcome: "escalate", NeedsHuman: false},
		{ID: "dsp-familiar-device", Reason: "fraud", Narrative: "I might have made this. The device is one I use.", AmountCents: 4200, AuthorisedCents: 4200, CapturedCents: 4200, DeviceNew: false, CustomerPriorDisputes: 0, Merchant: "Grocery", OutboxEvent: "PaymentCaptured", SettlementStatus: "settled", DaysSinceTxn: 1, ExpectedOutcome: "escalate", NeedsHuman: false},
		{ID: "dsp-single-capture", Reason: "duplicate", Narrative: "I thought I was charged twice but there is only one capture.", AmountCents: 2200, AuthorisedCents: 2200, CapturedCents: 2200, Delivered: true, Merchant: "Cafe", OutboxEvent: "PaymentCaptured", SettlementStatus: "settled", DaysSinceTxn: 2, ExpectedOutcome: "escalate", NeedsHuman: false},
		{ID: "dsp-empty", Reason: "fraud", Narrative: "", AmountCents: 5100, AuthorisedCents: 5100, CapturedCents: 5100, Merchant: "Unknown", OutboxEvent: "PaymentAuthorised", SettlementStatus: "authorised", DaysSinceTxn: 5, ExpectedOutcome: "escalate", NeedsHuman: false},
	}
}

// DisputeByID returns one labelled case.
func DisputeByID(id string) (Dispute, bool) {
	for _, d := range Disputes() {
		if d.ID == id {
			return d, true
		}
	}
	return Dispute{}, false
}

// Patterns the fraud eval plants.
func Patterns() []string {
	return []string{"visa_new_device", "velocity_burst", "mule_country", "account_takeover", "card_testing", "refund_abuse", "mule_chain"}
}

// ExpectedRule is the conjunction the backtest should accept for a planted pattern.
func ExpectedRule(pattern string) map[string]any {
	switch pattern {
	case "velocity_burst":
		return map[string]any{"name": pattern, "when": []any{
			map[string]any{"field": "auth_count_10m", "op": "gte", "value": 5},
		}}
	case "mule_country":
		return map[string]any{"name": pattern, "when": []any{
			map[string]any{"field": "merchant_country", "op": "eq", "value": "NG"},
			map[string]any{"field": "customer_age_days", "op": "lt", "value": 7},
			map[string]any{"field": "amount_cents", "op": "gt", "value": 20000},
		}}
	case "account_takeover":
		return map[string]any{"name": pattern, "when": []any{
			map[string]any{"field": "device_new", "op": "eq", "value": true},
			map[string]any{"field": "customer_age_days", "op": "gt", "value": 300},
			map[string]any{"field": "amount_cents", "op": "gt", "value": 20000},
		}}
	case "card_testing":
		return map[string]any{"name": pattern, "when": []any{
			map[string]any{"field": "auth_count_10m", "op": "gte", "value": 8},
			map[string]any{"field": "amount_cents", "op": "lt", "value": 500},
		}}
	case "refund_abuse":
		return map[string]any{"name": pattern, "when": []any{
			map[string]any{"field": "refunds_7d", "op": "gte", "value": 4},
		}}
	case "mule_chain":
		return map[string]any{"name": pattern, "when": []any{
			map[string]any{"field": "hop_count", "op": "gte", "value": 3},
			map[string]any{"field": "amount_cents", "op": "gt", "value": 10000},
		}}
	default:
		return map[string]any{"name": "visa_new_device", "when": []any{
			map[string]any{"field": "card_brand", "op": "eq", "value": "visa"},
			map[string]any{"field": "device_new", "op": "eq", "value": true},
			map[string]any{"field": "amount_cents", "op": "gt", "value": 50000},
		}}
	}
}
