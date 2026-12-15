package main

import (
	"context"
	"database/sql"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"syscall"
	"time"
	_ "time/tzdata" // embed the IANA tz database: time.LoadLocation must work on machines with no Go toolchain (#847)

	"fyne.io/systray"

	arxbase "arx/internal/config"
	arxdb "arx/internal/db"
)

// AppVersion is set at build time via -ldflags from the top entry in CHANGELOG.md.
var AppVersion = "dev"

var h *Handler

func main() {
	if headlessEnabled() {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		code := runHeadless(ctx, startServer, func() { h.CloseDB() })
		stop()
		os.Exit(code)
	}
	// Ctrl+C / SIGTERM quit via the tray so onExit closes the DB instead of the process dying mid-flight.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		systray.Quit()
	}()
	systray.Run(onReady, onExit)
}

// startServer does the startup shared by the tray and headless paths and returns the
// server and its port. onStopped runs if the listener stops.
func startServer(onStopped func()) (*http.Server, string) {
	cfg := arxbase.Load(AppVersion)

	var database *sql.DB
	if dsn := cfg.DSN(); dsn != "" {
		if conn, err := arxdb.Connect(dsn); err == nil {
			database = conn
			log.Println("arx: auto-connected to database")
		} else {
			log.Printf("arx: auto-connect failed (open Settings to reconnect): %v", err)
		}
	} else {
		log.Println("arx: no database password configured — open Settings to connect")
	}

	h = New(database, cfg, templatesFS, releaseNotesData)
	if err := h.loadTemplates(); err != nil {
		log.Fatalf("arx: template parse error: %v", err)
	}
	h.CheckSchemaVersion(context.Background())
	h.loadCompanyLogo(context.Background())
	h.loadPartCategories(context.Background())
	h.loadDigiKeyCredentials(context.Background())

	if cfg.DebugMode && !headlessEnabled() {
		openDebugConsole()
	}

	router, _ := buildRouter(h)
	server := &http.Server{
		Addr:    "127.0.0.1:" + cfg.Port,
		Handler: router,
	}
	go func() {
		log.Printf("Arx: starting on %s", server.Addr)
		if err := server.ListenAndServe(); err != nil {
			log.Printf("Arx: server stopped: %v", err)
			onStopped()
		}
	}()
	return server, cfg.Port
}

func onReady() {
	_, port := startServer(systray.Quit)
	url := "http://localhost:" + port
	go openWhenReady(url, port)

	systray.SetIcon(appIcon())
	systray.SetTooltip("Arx")

	mOpen := systray.AddMenuItem("Open Arx", "Open Arx in browser")
	systray.AddSeparator()
	mQuit := systray.AddMenuItem("Quit", "Quit Arx")

	go func() {
		for {
			select {
			case <-mOpen.ClickedCh:
				_ = openURL(url)
			case <-mQuit.ClickedCh:
				systray.Quit()
			}
		}
	}()
}

func onExit() {
	if h != nil {
		h.CloseDB()
	}
}

func openWhenReady(url, port string) {
	for range 40 {
		c, err := net.DialTimeout("tcp", "127.0.0.1:"+port, 50*time.Millisecond)
		if err == nil {
			c.Close()
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	_ = openURL(url)
}

// openURL opens url in the system's default browser. Arx only ever opens its own
// localhost URL, so no input-sanitization is needed here.
func openURL(url string) error {
	switch runtime.GOOS {
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
	case "darwin":
		return exec.Command("open", url).Start()
	default:
		return exec.Command("xdg-open", url).Start()
	}
}

// headlessEnabled reports whether ARX_HEADLESS=1: serve with no systray (container, StartOS).
func headlessEnabled() bool { return os.Getenv("ARX_HEADLESS") == "1" }

// runHeadless starts the server and blocks until ctx is cancelled (clean shutdown, 0)
// or the listener stops on its own (1).
func runHeadless(ctx context.Context, start func(onStopped func()) (*http.Server, string), closeDB func()) int {
	stopped := make(chan struct{}, 1)
	server, _ := start(func() {
		select {
		case stopped <- struct{}{}:
		default:
		}
	})
	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		err := server.Shutdown(shutdownCtx)
		cancel()
		closeDB()
		if err != nil {
			log.Printf("Arx: shutdown: %v", err)
			return 1
		}
		return 0
	case <-stopped:
		log.Printf("Arx: listener failed, exiting")
		closeDB()
		return 1
	}
}
