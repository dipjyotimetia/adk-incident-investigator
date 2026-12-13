// Command approve sends a human decision to a paused investigation.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
)

func main() {
	base := flag.String("url", env("INVESTIGATOR_URL", "http://localhost:8080"), "investigator base URL")
	sessionID := flag.String("session", "", "investigation session id")
	approver := flag.String("approver", env("APPROVER", "dipjyoti"), "name recorded on the approval")
	reject := flag.Bool("reject", false, "reject the proposal")
	flag.Parse()
	if *sessionID == "" {
		fmt.Fprintln(os.Stderr, "usage: approve -session <id> [-reject] [-approver name] [-url http://localhost:8080]")
		os.Exit(2)
	}
	body, _ := json.Marshal(map[string]any{"approved": !*reject, "approver": *approver})
	req, err := http.NewRequest(http.MethodPost, *base+"/api/investigations/"+*sessionID+"/decision", bytes.NewReader(body))
	if err != nil {
		fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	fmt.Printf("%s\n%s\n", resp.Status, b)
	if resp.StatusCode >= 300 {
		os.Exit(1)
	}
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
