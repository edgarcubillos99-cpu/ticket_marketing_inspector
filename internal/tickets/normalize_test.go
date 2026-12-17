package tickets

import (
	"agente_marketing/internal/domain"
	"testing"
)

func TestFiltrarTicketsValidos(t *testing.T) {
	tickets := map[string]domain.TicketItem{
		"1": {
			TicketID:  "1",
			Subject:   "Solicitud Nueva - Bayamón",
			Timestamp: "100",
			Metadata:  &domain.TicketMetadata{SLA: "Residencial"},
		},
		"2": {
			TicketID:  "2",
			Subject:   "Solicitud Nueva Test Automatico",
			Timestamp: "200",
			Metadata:  &domain.TicketMetadata{SLA: "Residencial"},
		},
		"3": {
			TicketID:  "3",
			Subject:   "Solicitud Nueva Comercial",
			Timestamp: "300",
			Metadata:  &domain.TicketMetadata{SLA: "Comercial"},
		},
		"4": {
			TicketID:  "4",
			Subject:   "Cambio de plan",
			Timestamp: "400",
			Metadata:  &domain.TicketMetadata{SLA: "Residencial"},
		},
		"5": {
			TicketID:  "5",
			Subject:   "solicitud de nuevo servicio test automatico residencial",
			Timestamp: "500",
			Metadata:  &domain.TicketMetadata{SLA: "Residencial"},
		},
		"6": {
			TicketID:  "6",
			Subject:   "SOLICITUD NUEVA Ponce",
			Timestamp: "50",
			Metadata:  &domain.TicketMetadata{SLA: "Residencial"},
		},
		"7": {
			TicketID:  "7",
			Subject:   "Solicitud Nueva - Fibra",
			Timestamp: "600",
			QName:     "Cola FX",
			Metadata:  &domain.TicketMetadata{SLA: "Residencial"},
		},
	}

	got := filtrarTicketsValidos(tickets)
	if len(got) != 2 {
		t.Fatalf("esperaba 2 tickets, obtuve %d", len(got))
	}
	if got[0].TicketID.String() != "1" || got[1].TicketID.String() != "6" {
		t.Fatalf("orden inesperado: %s, %s", got[0].TicketID, got[1].TicketID)
	}
}

func TestParsearRespuestaIA(t *testing.T) {
	raw := "```json\n{\n  \"Ticket ID\": 12345,\n  \"Tipo de Cliente\": \"Residencial\",\n  \"Subject\": \"Solicitud Nueva\",\n  \"Pueblo\": \"Ponce\",\n  \"Fecha y Hora\": \"2026-08-01 13:00:00\",\n  \"Referred by\": \"Social Media\",\n  \"Estatus\": \"Instalada\",\n  \"Motivo (No Instalada)\": \"Cobertura Negativa\",\n  \"Plan Instalado\": \"50 Mb\",\n  \"Agente\": \"Gabriela Silva <gsilva@osnetpr.com>\"\n}\n```"

	got, err := parsearRespuestaIA(raw, "999")
	if err != nil {
		t.Fatal(err)
	}
	if got.TicketID != "12345" {
		t.Fatalf("Ticket ID=%q", got.TicketID)
	}
	if got.Estatus != EstatusInstalada || got.PlanInstalado != "50Mb" || got.MotivoNoInst != "" || got.Pueblo != "Ponce" || got.Agente != "Gabriela Silva" {
		t.Fatalf("campos inesperados: %+v", got)
	}
}

func TestParsearRespuestaIAValidaciones(t *testing.T) {
	t.Run("en proceso normaliza a En espera y limpia campos cruzados", func(t *testing.T) {
		raw := `{"Ticket ID":"10","Estatus":"En proceso","Motivo (No Instalada)":"No contesta","Plan Instalado":"25mb"}`
		got, err := parsearRespuestaIA(raw, "10")
		if err != nil {
			t.Fatal(err)
		}
		if got.Estatus != EstatusEnEspera || got.MotivoNoInst != "" || got.PlanInstalado != "" {
			t.Fatalf("resultado inesperado: %+v", got)
		}
	})

	t.Run("no instalada normaliza motivo y limpia plan", func(t *testing.T) {
		raw := `{"Ticket ID":"11","Estatus":"no instalado","Motivo (No Instalada)":"cobertura negativa","Plan Instalado":"100Mb"}`
		got, err := parsearRespuestaIA(raw, "11")
		if err != nil {
			t.Fatal(err)
		}
		if got.Estatus != EstatusNoInstalada || got.MotivoNoInst != "Cobertura Negativa" || got.PlanInstalado != "" {
			t.Fatalf("resultado inesperado: %+v", got)
		}
	})

	t.Run("no instalada con motivo fuera de catalogo cae en no indica", func(t *testing.T) {
		raw := `{"Ticket ID":"12","Estatus":"No Instalada","Motivo (No Instalada)":"razon inventada"}`
		got, err := parsearRespuestaIA(raw, "12")
		if err != nil {
			t.Fatal(err)
		}
		if got.MotivoNoInst != "no indica" {
			t.Fatalf("esperaba 'no indica', obtuve %q", got.MotivoNoInst)
		}
	})

	t.Run("estatus invalido devuelve error", func(t *testing.T) {
		raw := `{"Ticket ID":"13","Estatus":"Cancelado"}`
		if _, err := parsearRespuestaIA(raw, "13"); err == nil {
			t.Fatal("esperaba error por estatus inválido")
		}
	})
}
