// Command approve sends a human decision to a paused investigation.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"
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
	body, err := json.Marshal(map[string]any{"approved": !*reject, "approver": *approver})
	if err != nil {
		fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, *base+"/api/investigations/"+*sessionID+"/decision", bytes.NewReader(body))
	if err != nil {
		fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		fatal(err)
	}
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
