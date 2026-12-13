// Command mcp serves one read-only MCP tool server.
package main

import (
	"log"
	"net/http"
	"os"

	invmcp "github.com/dipjyoti-metia/incident-investigator/mcp"
)

func main() {
	kind := env("MCP_KIND", "traces")
	if len(os.Args) > 1 {
		kind = os.Args[1]
	}
	addr := env("ADDR", ":8091")
	b := invmcp.Backend{
		JaegerURL:     os.Getenv("JAEGER_URL"),
		PrometheusURL: os.Getenv("PROMETHEUS_URL"),
		OpenSearchURL: os.Getenv("OPENSEARCH_URL"),
		PaymentsURL:   os.Getenv("PAYMENTS_URL"),
	}
	servers := invmcp.Servers(b)
	server, ok := servers[kind]
	if !ok {
		log.Fatalf("unknown MCP kind %q (traces, metrics, logs, kafka, flags)", kind)
	}
	log.Printf("mcp %s listening on %s/mcp", kind, addr)
	if err := http.ListenAndServe(addr, invmcp.Handler(server)); err != nil {
		log.Fatal(err)
	}
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
