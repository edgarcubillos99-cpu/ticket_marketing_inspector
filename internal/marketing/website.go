package marketing

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"agente_marketing/internal/config"
	"agente_marketing/internal/domain"
)

type GA4Property struct {
	Sitio      string
	PropertyID string // solo dígitos, sin prefijo "properties/"
}

type GA4Client struct {
	baseURL      string
	clientID     string
	clientSecret string
	refreshToken string
	properties   []GA4Property
	http         *http.Client

	mu          sync.Mutex
	accessToken string
	tokenExpiry time.Time
}

func NewGA4Client(cfg *config.Config) (*GA4Client, error) {
	props, err := parseGA4PropertyMap(cfg.GA4PropertyMap)
	if err != nil {
		return nil, err
	}
	return &GA4Client{
		baseURL:      "https://analyticsdata.googleapis.com/v1beta",
		clientID:     cfg.GA4OauthClientID(),
		clientSecret: cfg.GA4OauthClientSecret(),
		refreshToken: cfg.GA4OauthRefreshToken(),
		properties:   props,
		http:         &http.Client{Timeout: 120 * time.Second},
	}, nil
}

// parseGA4PropertyMap: "Sitio1:111111111;Sitio2:222222222;Sitio3:333333333"
func parseGA4PropertyMap(raw string) ([]GA4Property, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, fmt.Errorf("GA4_PROPERTY_MAP vacío")
	}
	var out []GA4Property
	seen := map[string]bool{}
	for _, part := range strings.Split(raw, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		sitio, prop, ok := strings.Cut(part, ":")
		if !ok {
			return nil, fmt.Errorf("GA4_PROPERTY_MAP: entrada inválida %q (usa Sitio:PropertyID)", part)
		}
		sitio = strings.TrimSpace(sitio)
		prop = normalizeGA4PropertyID(prop)
		if sitio == "" || prop == "" {
			return nil, fmt.Errorf("GA4_PROPERTY_MAP: sitio o property_id vacío en %q", part)
		}
		if seen[sitio+"|"+prop] {
			continue
		}
		seen[sitio+"|"+prop] = true
		out = append(out, GA4Property{Sitio: sitio, PropertyID: prop})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("GA4_PROPERTY_MAP no tiene entradas válidas")
	}
	return out, nil
}

func normalizeGA4PropertyID(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndex(s, "properties/"); i >= 0 {
		s = s[i+len("properties/"):]
	}
	return strings.Trim(s, "/")
}

func (c *GA4Client) Properties() []GA4Property {
	cp := make([]GA4Property, len(c.properties))
	copy(cp, c.properties)
	return cp
}

func (c *GA4Client) ensureToken() (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.accessToken != "" && time.Now().Before(c.tokenExpiry.Add(-60*time.Second)) {
		return c.accessToken, nil
	}
	tok, exp, err := googleRefreshAccessToken(c.http, c.clientID, c.clientSecret, c.refreshToken)
	if err != nil {
		return "", err
	}
	c.accessToken = tok
	c.tokenExpiry = exp
	return c.accessToken, nil
}

// Fetch obtiene métricas mensuales (Visitas = sessions, Vistas = screenPageViews)
// de todas las propiedades configuradas en GA4_PROPERTY_MAP.
func (c *GA4Client) Fetch(desde, hasta time.Time, loc *time.Location) ([]domain.MetricaWebsite, error) {
	inicio := domain.PrimerDiaMes(desde, loc)
	fin := domain.PrimerDiaMes(hasta, loc).AddDate(0, 1, 0).AddDate(0, 0, -1)
	hoy := time.Now().In(loc)
	if fin.After(hoy) {
		fin = hoy
	}
	if fin.Before(inicio) {
		return nil, nil
	}

	var out []domain.MetricaWebsite
	var errs []string
	for _, prop := range c.properties {
		rows, err := c.fetchProperty(prop, inicio, fin, loc)
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s (%s): %v", prop.Sitio, prop.PropertyID, err))
			continue
		}
		out = append(out, rows...)
	}
	if len(errs) > 0 {
		return out, fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return out, nil
}

func (c *GA4Client) fetchProperty(prop GA4Property, inicio, fin time.Time, loc *time.Location) ([]domain.MetricaWebsite, error) {
	token, err := c.ensureToken()
	if err != nil {
		return nil, err
	}

	bodyReq := map[string]any{
		"dateRanges": []map[string]string{
			{
				"startDate": inicio.Format("2006-01-02"),
				"endDate":   fin.Format("2006-01-02"),
			},
		},
		"dimensions": []map[string]string{
			{"name": "yearMonth"},
		},
		"metrics": []map[string]string{
			{"name": "sessions"},
			{"name": "screenPageViews"},
		},
		"orderBys": []map[string]any{
			{"dimension": map[string]string{"dimensionName": "yearMonth"}},
		},
		"limit": "10000",
	}
	payload, err := json.Marshal(bodyReq)
	if err != nil {
		return nil, err
	}

	endpoint := fmt.Sprintf("%s/properties/%s:runReport", strings.TrimRight(c.baseURL, "/"), prop.PropertyID)
	req, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("ga4 leer: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("ga4 HTTP %d: %s", resp.StatusCode, domain.Recortar(string(raw), 500))
	}

	var report struct {
		Rows []struct {
			DimensionValues []struct {
				Value string `json:"value"`
			} `json:"dimensionValues"`
			MetricValues []struct {
				Value string `json:"value"`
			} `json:"metricValues"`
		} `json:"rows"`
	}
	if err := json.Unmarshal(raw, &report); err != nil {
		return nil, fmt.Errorf("ga4 JSON: %w (%s)", err, domain.Recortar(string(raw), 300))
	}

	out := make([]domain.MetricaWebsite, 0, len(report.Rows)*2)
	for _, r := range report.Rows {
		if len(r.DimensionValues) == 0 || len(r.MetricValues) < 2 {
			continue
		}
		ym := strings.TrimSpace(r.DimensionValues[0].Value)
		mes, err := time.ParseInLocation("200601", ym, loc)
		if err != nil {
			continue
		}
		mes = domain.PrimerDiaMes(mes, loc)
		sessions, _ := strconv.ParseInt(strings.TrimSpace(r.MetricValues[0].Value), 10, 64)
		pageViews, _ := strconv.ParseInt(strings.TrimSpace(r.MetricValues[1].Value), 10, 64)

		out = append(out,
			domain.MetricaWebsite{
				Sitio:     prop.Sitio,
				Indicador: domain.IndicadorWebsiteVisitas,
				Mes:       mes,
				Cantidad:  sessions,
			},
			domain.MetricaWebsite{
				Sitio:     prop.Sitio,
				Indicador: domain.IndicadorWebsiteVistas,
				Mes:       mes,
				Cantidad:  pageViews,
			},
		)
	}
	return out, nil
}
