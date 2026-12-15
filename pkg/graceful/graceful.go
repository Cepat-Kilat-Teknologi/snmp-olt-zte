package graceful

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/pkg/logger"
	"go.uber.org/zap"
)

const defaultShutdownTimeout = 90 * time.Second

// shutdownTimeout reads SHUTDOWN_TIMEOUT from the environment and falls back to
// defaultShutdownTimeout when unset, invalid, or non-positive.
func shutdownTimeout() time.Duration {
	raw := os.Getenv("SHUTDOWN_TIMEOUT")
	if raw == "" {
		return defaultShutdownTimeout
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		logger.Warn("invalid SHUTDOWN_TIMEOUT, using default",
			zap.String("value", raw),
			zap.Duration("default", defaultShutdownTimeout))
		return defaultShutdownTimeout
	}
	return d
}

// Shutdown gracefully shuts down the HTTP server when the context is done or an OS signal is received.
// Supports both HTTP and HTTPS based on environment configuration.
// Set USE_TLS=true and provide TLS_CERT_FILE and TLS_KEY_FILE for HTTPS.
func Shutdown(ctx context.Context, server *http.Server) error {
	ch := make(chan error, 1)

	timeout := shutdownTimeout()

	useTLS := os.Getenv("USE_TLS") == "true"
	certFile := os.Getenv("TLS_CERT_FILE")
	keyFile := os.Getenv("TLS_KEY_FILE")

	go func() {
		var err error

		if useTLS {
			if certFile == "" || keyFile == "" {
				ch <- fmt.Errorf("TLS enabled but TLS_CERT_FILE or TLS_KEY_FILE not provided")
				close(ch)
				return
			}
			logger.Info("starting HTTPS server", zap.String("addr", server.Addr))
			err = server.ListenAndServeTLS(certFile, keyFile)
		} else {
			logger.Info("starting HTTP server", zap.String("addr", server.Addr))
			err = server.ListenAndServe()
		}

		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			ch <- fmt.Errorf("failed to start server: %w", err)
		}
		close(ch)
	}()

	signalCh := make(chan os.Signal, 1)
	signal.Notify(signalCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signalCh)

	select {
	case err := <-ch:
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			logger.Warn("graceful shutdown failed", zap.Error(err))
		}
	case sig := <-signalCh:
		logger.Info("received signal, shutting down gracefully",
			zap.String("signal", sig.String()),
			zap.Duration("timeout", timeout))

		shutdownCtx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			logger.Warn("graceful shutdown failed", zap.Error(err))
		}
	}

	return nil
}
