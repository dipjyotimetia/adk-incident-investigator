// Command adkweb serves the ADK web UI for the investigator, the fraud
// proposer, and the dispute resolver.
//
// With no arguments it listens on 127.0.0.1:8088:
//
//	adkweb
//
// That is the launcher invocation `web webui api`. Pass those words to
// override the defaults.
package main

import (
	"context"
	"log"
	"os"
	"strconv"
	"strings"

	"github.com/dipjyoti-metia/incident-investigator/internal/adkapp"
	"google.golang.org/adk/v2/cmd/launcher"
	"google.golang.org/adk/v2/cmd/launcher/full"
)

func main() {
	ctx := context.Background()
	app, err := adkapp.Open(ctx)
	if err != nil {
		log.Fatal(err)
	}
	defer app.Close()

	args := os.Args[1:]
	if len(args) == 0 {
		port := 8088
		if v := os.Getenv("ADKWEB_PORT"); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil {
				log.Fatal(err)
			}
			port = n
		}
		host := os.Getenv("ADKWEB_HOST")
		origin := os.Getenv("ADKWEB_PUBLIC_ORIGIN")
		args = adkapp.WebArgs(host, port, origin)
		shown := origin
		if shown == "" {
			shown = "http://127.0.0.1:" + strconv.Itoa(port)
		}
		log.Printf("ADK web UI %s/ui/  (debug trace API is on; do not expose this port on an untrusted network)", strings.TrimRight(shown, "/"))
	}

	cfg := &launcher.Config{
		SessionService: app.Sessions,
		AgentLoader:    app.Loader,
	}
	l := full.NewLauncher()
	if err := l.Execute(ctx, cfg, args); err != nil {
		log.Fatalf("adk web: %v\n\n%s", err, l.CommandLineSyntax())
	}
}
