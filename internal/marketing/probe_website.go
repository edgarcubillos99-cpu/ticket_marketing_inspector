package marketing

import (
	"fmt"
	"log"
	"time"

	"agente_marketing/internal/config"
	"agente_marketing/internal/domain"
)

func probeWebsite(cfg *config.Config) error {
	if !cfg.GA4Enabled() {
		return fmt.Errorf("faltan credenciales GA4 (GA4_PROPERTY_MAP y OAuth Google). Corre: go run . -google-oauth")
	}

	client, err := NewGA4Client(cfg)
	if err != nil {
		return err
	}

	fmt.Println("=== 1) OAuth (refresh → access token) ===")
	tok, err := client.ensureToken()
	if err != nil {
		return fmt.Errorf("oauth falló: %w", err)
	}
	fmt.Printf("OK — access token obtenido (%d chars)\n\n", len(tok))

	fmt.Println("=== 2) Propiedades GA4 configuradas ===")
	for _, p := range client.Properties() {
		fmt.Printf("  %-20s properties/%s\n", p.Sitio, p.PropertyID)
	}
	fmt.Println()

	loc, err := time.LoadLocation(cfg.CronTZ)
	if err != nil {
		loc = time.Local
	}
	hasta := domain.PrimerDiaMes(time.Now().In(loc), loc)
	desde := hasta.AddDate(0, -(cfg.MarketingMonthsLookback - 1), 0)

	fmt.Printf("=== 3) Reporte GA4 (%s → %s) ===\n", desde.Format("2006-01"), hasta.Format("2006-01"))
	rows, err := client.Fetch(desde, hasta, loc)
	if err != nil {
		fmt.Printf("AVISO/ERROR: %v\n", err)
		fmt.Println("Si el error es 403/ACCESS_TOKEN_SCOPE_INSUFFICIENT:")
		fmt.Println("  1) Habilita 'Google Analytics Data API' en Google Cloud Console")
		fmt.Println("  2) Reautoriza el token con: go run . -google-oauth")
		if len(rows) == 0 {
			return err
		}
	}
	fmt.Printf("OK — %d filas obtenidas\n", len(rows))
	for _, m := range rows {
		fmt.Printf("  %s | %-15s | %-8s | cantidad=%d\n",
			m.Mes.Format("2006-01"), m.Sitio, m.Indicador, m.Cantidad)
	}
	fmt.Println("\n=== Probe Website terminado ===")
	return nil
}

func RunProbeWebsite() {
	cfg, err := config.LoadConfig()
	if err != nil {
		log.Fatalf("config: %v", err)
	}
	if err := probeWebsite(cfg); err != nil {
		log.Fatalf("probe website: %v", err)
	}
}
