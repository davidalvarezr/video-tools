// Command vidtool-web serves the vidtool web app on this machine.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"

	"github.com/davidalvarezr/video-tools/internal/web"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "vidtool-web:", err)
		os.Exit(1)
	}
}

func run() error {
	home, _ := os.UserHomeDir()
	cacheDir, _ := os.UserCacheDir()
	dir := flag.String("dir", home, "the folder whose videos the web app can open")
	cache := flag.String("cache", filepath.Join(cacheDir, "vidtool", "analysis.json"),
		"where to remember which videos are worth compressing")
	history := flag.String("history", filepath.Join(cacheDir, "vidtool", "history.json"),
		"where to remember the videos already encoded")
	addr := flag.String("addr", "127.0.0.1:8080", "the address to listen on; keep it local, the page can encode and replace files")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	handler, root, err := web.New(ctx, *dir, *cache, *history)
	if err != nil {
		return err
	}
	l, err := net.Listen("tcp", *addr)
	if err != nil {
		return err
	}
	fmt.Printf("serving the videos of %s on http://%s\n", root, l.Addr())

	srv := &http.Server{Handler: handler}
	go func() {
		<-ctx.Done()
		// Close rather than Shutdown: the event streams never end on their own.
		srv.Close()
	}()
	if err := srv.Serve(l); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
