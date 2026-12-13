package mockmodel

import "testing"

func TestMatchFaultPrefersSymptoms(t *testing.T) {
	text := `flags list duplicateEvents off and claim: connection pool exhausted waiting for lock`
	f := matchFault(text)
	if f.Name != "ledgerDbLockContention" {
		t.Fatalf("got %s", f.Name)
	}
}

func TestMatchFaultStubCatalogue(t *testing.T) {
	text := `{"fault":"poisonMessage","mechanism":"poison message","symptom":"DLQ"}`
	f := matchFault(text)
	if f.Name != "poisonMessage" {
		t.Fatalf("got %s", f.Name)
	}
}

func TestMatchFaultCacheStampede(t *testing.T) {
	f := matchFault(`inventory logs cache_miss_storm ttl_seconds=5`)
	if f.Name != "cacheStampede" || f.Action != "toggle-flag" {
		t.Fatalf("got %+v", f)
	}
}
