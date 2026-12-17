package marketing

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"agente_marketing/internal/domain"
)

func TestParseGA4PropertyMap(t *testing.T) {
	props, err := parseGA4PropertyMap("Sitio1:111111111; Sitio2:properties/222222222 ; Sitio3:333333333")
	if err != nil {
		t.Fatalf("error inesperado: %v", err)
	}
	if len(props) != 3 {
		t.Fatalf("esperaba 3 propiedades, obtuve %d", len(props))
	}
	if props[0].Sitio != "Sitio1" || props[0].PropertyID != "111111111" {
		t.Fatalf("prop[0] inesperado: %+v", props[0])
	}
	if props[1].Sitio != "Sitio2" || props[1].PropertyID != "222222222" {
		t.Fatalf("prop[1] inesperado: %+v", props[1])
	}
	if props[2].Sitio != "Sitio3" || props[2].PropertyID != "333333333" {
		t.Fatalf("prop[2] inesperado: %+v", props[2])
	}

	if _, err := parseGA4PropertyMap("sin_dos_puntos"); err == nil {
		t.Fatal("esperaba error por formato inválido")
	}
}

func TestGA4ClientFetch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("esperaba POST, obtuve %s", r.Method)
		}
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Errorf("Authorization inesperado: %q", r.Header.Get("Authorization"))
		}
		if strings.Contains(r.URL.Path, "/properties/111111111:runReport") {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"rows": []map[string]any{
					{
						"dimensionValues": []map[string]string{{"value": "202601"}},
						"metricValues":    []map[string]string{{"value": "12000"}, {"value": "15000"}},
					},
					{
						"dimensionValues": []map[string]string{{"value": "202602"}},
						"metricValues":    []map[string]string{{"value": "9500"}, {"value": "13000"}},
					},
				},
			})
			return
		}
		if strings.Contains(r.URL.Path, "/properties/222222222:runReport") {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"rows": []map[string]any{
					{
						"dimensionValues": []map[string]string{{"value": "202601"}},
						"metricValues":    []map[string]string{{"value": "500"}, {"value": "800"}},
					},
				},
			})
			return
		}
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer srv.Close()

	client := &GA4Client{
		baseURL:     srv.URL,
		http:        srv.Client(),
		accessToken: "test-token",
		tokenExpiry: time.Now().Add(time.Hour),
		properties: []GA4Property{
			{Sitio: "Sitio1", PropertyID: "111111111"},
			{Sitio: "Sitio2", PropertyID: "222222222"},
		},
	}

	loc, _ := time.LoadLocation("America/Puerto_Rico")
	desde := time.Date(2026, 1, 1, 0, 0, 0, 0, loc)
	hasta := time.Date(2026, 2, 1, 0, 0, 0, 0, loc)

	rows, err := client.Fetch(desde, hasta, loc)
	if err != nil {
		t.Fatalf("Fetch falló: %v", err)
	}
	if len(rows) != 6 {
		t.Fatalf("esperaba 6 filas (2 meses*2 + 1 mes*2), obtuve %d: %+v", len(rows), rows)
	}
	if rows[0].Sitio != "Sitio1" || rows[0].Indicador != domain.IndicadorWebsiteVisitas || rows[0].Cantidad != 12000 {
		t.Fatalf("fila 0 inesperada: %+v", rows[0])
	}
	if rows[1].Sitio != "Sitio1" || rows[1].Indicador != domain.IndicadorWebsiteVistas || rows[1].Cantidad != 15000 {
		t.Fatalf("fila 1 inesperada: %+v", rows[1])
	}
	if rows[4].Sitio != "Sitio2" || rows[4].Indicador != domain.IndicadorWebsiteVisitas || rows[4].Cantidad != 500 {
		t.Fatalf("fila 4 inesperada: %+v", rows[4])
	}
}
