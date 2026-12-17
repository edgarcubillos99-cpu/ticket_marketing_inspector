// El binario queda en la raíz para que `go run .` y Docker sigan igual.
// El dominio está en internal/{config,domain,store,tickets,marketing}.
package main

import (
	"flag"
	"log"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/robfig/cron/v3"

	"agente_marketing/internal/config"
	"agente_marketing/internal/marketing"
	"agente_marketing/internal/store"
	"agente_marketing/internal/tickets"
)

func main() {
	once := flag.Bool("once", false, "Ejecuta el flujo una sola vez y termina")
	backfill := flag.Bool("backfill", false, "Recorre mes a mes desde BACKFILL_FROM (2024-01-01) hasta hoy y termina")
	force := flag.Bool("force", false, "Re-analiza tickets aunque su ultima_actividad no haya cambiado en Ubersmith")
	marketingOnly := flag.Bool("marketing-only", false, "Ejecuta solo sincronización de marketing (redes/ads/gmb/emails/website) y termina")
	websiteOnly := flag.Bool("website-only", false, "Ejecuta solo sincronización de Google Analytics 4 (website_metricas) y termina")
	probeGAds := flag.Bool("probe-google-ads", false, "Prueba credenciales Google Ads + clasificación Residencial/Comercial y termina")
	probeGMB := flag.Bool("probe-gmb", false, "Prueba OAuth + listado de sedes Google Business Profile y termina")
	probeEmails := flag.Bool("probe-emails", false, "Prueba Gravity Forms / WP Mail SMTP y termina")
	probeWebsite := flag.Bool("probe-website", false, "Prueba Google Analytics 4 (visitas/vistas por sitio) y termina")
	googleOAuth := flag.Bool("google-oauth", false, "Abre el flujo OAuth de Google (Ads + Business Profile + Analytics) y muestra el refresh token")
	flag.Parse()

	if *googleOAuth {
		marketing.RunGoogleOAuth()
		return
	}
	if *probeGAds {
		marketing.RunProbeGoogleAds()
		return
	}
	if *probeGMB {
		marketing.RunProbeGMB()
		return
	}
	if *probeEmails {
		marketing.RunProbeEmails()
		return
	}
	if *probeWebsite {
		marketing.RunProbeWebsite()
		return
	}

	cfg, err := config.LoadConfig()
	if err != nil {
		log.Fatalf("config: %v", err)
	}

	db, err := store.NewStore(cfg)
	if err != nil {
		log.Fatalf("mysql: %v", err)
	}
	defer db.Close()

	ubersmith := tickets.NewUbersmithClient(cfg)
	analizador := tickets.NewAnalizador(cfg)
	syncOpts := tickets.SyncOptions{Force: *force}

	var ejecutando atomic.Bool
	run := func() {
		if !ejecutando.CompareAndSwap(false, true) {
			log.Println("Ejecución anterior aún en curso; se omite este disparo del scheduler")
			return
		}
		defer ejecutando.Store(false)

		if err := tickets.EjecutarFlujoConOpciones(cfg, ubersmith, analizador, db, syncOpts); err != nil {
			log.Printf("flujo tickets: %v", err)
		}
		if err := marketing.EjecutarFlujo(cfg, db); err != nil {
			log.Printf("flujo marketing: %v", err)
		}
	}

	if *marketingOnly {
		log.Println("Ejecutando solo marketing (redes/ads/gmb/emails/website)...")
		if err := marketing.EjecutarFlujo(cfg, db); err != nil {
			log.Fatalf("marketing: %v", err)
		}
		return
	}
	if *websiteOnly {
		log.Println("Ejecutando solo website (GA4)...")
		if err := marketing.EjecutarWebsite(cfg, db); err != nil {
			log.Fatalf("website: %v", err)
		}
		return
	}

	if !*once && !*backfill {
		startHealthServer(cfg.Port)
	}

	if *backfill || cfg.Backfill {
		log.Println("Ejecutando backfill mensual...")
		if err := tickets.EjecutarBackfillConOpciones(cfg, ubersmith, analizador, db, syncOpts); err != nil {
			log.Fatalf("backfill: %v", err)
		}
		if err := marketing.EjecutarBackfill(cfg, db); err != nil {
			log.Fatalf("backfill marketing: %v", err)
		}
		if *backfill {
			return
		}
		log.Println("Backfill inicial completado; pasando al scheduler periódico...")
	} else if *once || cfg.RunOnStart {
		log.Println("Ejecutando flujo ahora...")
		run()
		if *once {
			return
		}
	}

	loc, err := time.LoadLocation(cfg.CronTZ)
	if err != nil {
		log.Fatalf("zona horaria %s: %v", cfg.CronTZ, err)
	}

	c := cron.New(cron.WithLocation(loc))
	if _, err := c.AddFunc(cfg.CronSpec, run); err != nil {
		log.Fatalf("cron %q: %v", cfg.CronSpec, err)
	}
	c.Start()

	entries := c.Entries()
	if len(entries) > 0 {
		log.Printf("Scheduler activo (%s %s). Próxima ejecución: %s",
			cfg.CronSpec, cfg.CronTZ, entries[0].Next.Format(time.RFC3339))
	}
	if cfg.MarketingEnabled() {
		log.Println("Marketing (redes/ads/gmb/emails/website): habilitado en el scheduler")
	} else {
		log.Println("Marketing (redes/ads/gmb/emails/website): deshabilitado hasta completar variables (Infisical o .env)")
	}

	select {}
}

func startHealthServer(port string) {
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})

	addr := ":" + port
	go func() {
		log.Printf("HTTP health en http://0.0.0.0%s/health", addr)
		if err := http.ListenAndServe(addr, mux); err != nil {
			log.Fatalf("http: %v", err)
		}
	}()
}
