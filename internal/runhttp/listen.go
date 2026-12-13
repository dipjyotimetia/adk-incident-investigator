// Package runhttp starts HTTP servers with signal-aware shutdown.
package runhttp

import (
	"context"
	"errors"
	"net/http"
	"time"
)

// ListenAndServe runs h on addr until ctx is cancelled or the server fails.
// On cancellation it shuts the server down with a short grace period.
func ListenAndServe(ctx context.Context, addr string, h http.Handler) error {
	srv := &http.Server{Addr: addr, Handler: h}
	errc := make(chan error, 1)
	go func() {
		err := srv.ListenAndServe()
		if errors.Is(err, http.ErrServerClosed) {
			errc <- nil
			return
		}
		errc <- err
	}()
	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
		return <-errc
	case err := <-errc:
		return err
	}
}
