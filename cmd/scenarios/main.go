// Command scenarios prints the demo incident catalogue.
package main

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/dipjyoti-metia/incident-investigator/internal/scenario"
)

func main() {
	type row struct {
		ID          string `json:"id"`
		Title       string `json:"title"`
		Fault       string `json:"fault"`
		Alert       string `json:"alert"`
		RootCause   string `json:"root_cause"`
		Remediation string `json:"remediation"`
	}
	out := make([]row, 0, len(scenario.Catalogue))
	for _, s := range scenario.Catalogue {
		out = append(out, row{
			ID: s.ID, Title: s.Title, Fault: s.Fault,
			Alert: s.Alert.Name, RootCause: s.RootCause, Remediation: s.Remediation,
		})
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(out); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
