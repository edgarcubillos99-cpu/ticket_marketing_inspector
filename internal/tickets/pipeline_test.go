package tickets

import (
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"

	"agente_marketing/internal/config"
	"agente_marketing/internal/domain"
)

type fakeAPI struct {
	mu      sync.Mutex
	tickets map[string]domain.TicketItem
	posts   map[string][]domain.TicketPost
	calls   [][2]time.Time
	gets    []string
}

func (f *fakeAPI) ListarTicketsEnRango(begin, end time.Time) (map[string]domain.TicketItem, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, [2]time.Time{begin, end})
	out := make(map[string]domain.TicketItem)
	for id, t := range f.tickets {
		act := parseUnixTS(t.Activity.String())
		if act < begin.Unix() {
			continue
		}
		if !end.IsZero() && act > end.Unix() {
			continue
		}
		out[id] = t
	}
	return out, nil
}

func (f *fakeAPI) ObtenerTicket(ticketID string) (*domain.TicketItem, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.gets = append(f.gets, ticketID)
	t := f.tickets[ticketID]
	return &t, nil
}

func (f *fakeAPI) ListarPosts(ticketID string) ([]domain.TicketPost, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.posts[ticketID], nil
}

type fakeIA struct {
	mu       sync.Mutex
	failIDs  map[string]bool
	analized []string
}

func (f *fakeIA) Analizar(ticket domain.TicketNormalizado) (domain.TicketNormalizado, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.analized = append(f.analized, ticket.TicketID)
	if f.failIDs[ticket.TicketID] {
		return domain.TicketNormalizado{}, errors.New("timeout simulado IA")
	}
	ticket.Estatus = EstatusInstalada
	ticket.PlanInstalado = "50Mb"
	ticket.MotivoNoInst = ""
	return ticket, nil
}

type fakeStore struct {
	mu     sync.Mutex
	cursor int64
	saved  map[int64]domain.TicketNormalizado
}

func newFakeStore() *fakeStore {
	return &fakeStore{saved: make(map[int64]domain.TicketNormalizado)}
}

func (s *fakeStore) ObtenerCursorTickets() (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cursor, nil
}

func (s *fakeStore) GuardarCursorTickets(ts int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ts > s.cursor {
		s.cursor = ts
	}
	return nil
}

func (s *fakeStore) ObtenerUltimaActividadTickets(ids []int64) (map[int64]int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[int64]int64)
	for _, id := range ids {
		if t, ok := s.saved[id]; ok && t.UltimaActividad > 0 {
			out[id] = t.UltimaActividad
		}
	}
	return out, nil
}

func (s *fakeStore) UpsertTicket(t domain.TicketNormalizado) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	id, err := strconv.ParseInt(t.TicketID, 10, 64)
	if err != nil {
		return err
	}
	s.saved[id] = t
	return nil
}

func makeTicket(id string, created, activity int64) domain.TicketItem {
	return domain.TicketItem{
		TicketID:  domain.SoftString(id),
		Subject:   domain.SoftString("Solicitud Nueva:(Humacao) Cliente " + id),
		Timestamp: domain.SoftString(strconv.FormatInt(created, 10)),
		Activity:  domain.SoftString(strconv.FormatInt(activity, 10)),
		TypeName:  "Closed",
		Metadata:  &domain.TicketMetadata{SLA: "Residencial", Municipio: "Humacao"},
	}
}

func TestEjecutarFlujoIncrementalDetectaSoloActividadNueva(t *testing.T) {
	baseTime := time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)
	origNow := nowFunc
	t.Cleanup(func() { nowFunc = origNow })
	nowFunc = func() time.Time { return baseTime }

	t1Act := baseTime.Add(-2 * time.Hour).Unix()
	t2Act := baseTime.Add(-1 * time.Hour).Unix()

	api := &fakeAPI{
		tickets: map[string]domain.TicketItem{
			"1001": makeTicket("1001", baseTime.Add(-60*24*time.Hour).Unix(), t1Act),
			"1002": makeTicket("1002", baseTime.Add(-50*24*time.Hour).Unix(), t2Act),
		},
		posts: map[string][]domain.TicketPost{},
	}
	ia := &fakeIA{}
	st := newFakeStore()
	cfg := &config.Config{Workers: 2}

	// Corrida 1: sin cursor previo -> revisa ambos tickets y avanza el cursor.
	if err := EjecutarFlujo(cfg, api, ia, st); err != nil {
		t.Fatalf("corrida 1: %v", err)
	}
	if len(ia.analized) != 2 {
		t.Fatalf("corrida 1 esperaba 2 análisis IA, obtuve %d", len(ia.analized))
	}
	if st.cursor != baseTime.Unix() {
		t.Fatalf("cursor esperado %d, obtuve %d", baseTime.Unix(), st.cursor)
	}
	if st.saved[1001].UltimaActividad != t1Act || st.saved[1002].UltimaActividad != t2Act {
		t.Fatalf("ultima_actividad no guardada: %+v", st.saved)
	}

	// Corrida 2 (2 min después, dentro del margen de 5 min): el ticket 1002 sigue
	// saliendo en la ventana de overlap, pero como su activity no cambió se omite sin llamar a IA.
	t2OverlapAct := baseTime.Add(-2 * time.Minute).Unix()
	api.tickets["1002"] = makeTicket("1002", baseTime.Add(-50*24*time.Hour).Unix(), t2OverlapAct)
	st.saved[1002] = domain.TicketNormalizado{TicketID: "1002", UltimaActividad: t2OverlapAct}
	nowFunc = func() time.Time { return baseTime.Add(2 * time.Minute) }
	ia.analized = nil
	api.gets = nil
	if err := EjecutarFlujo(cfg, api, ia, st); err != nil {
		t.Fatalf("corrida 2: %v", err)
	}
	if len(ia.analized) != 0 || len(api.gets) != 0 {
		t.Fatalf("corrida 2 no debía revisar tickets sin cambios; ia=%v gets=%v", ia.analized, api.gets)
	}

	// Corrida 3: solo ticket 1001 recibe nueva actividad -> revisa ÚNICAMENTE el 1001.
	nuevaAct := baseTime.Add(15 * time.Minute).Unix()
	api.tickets["1001"] = makeTicket("1001", baseTime.Add(-60*24*time.Hour).Unix(), nuevaAct)
	nowFunc = func() time.Time { return baseTime.Add(20 * time.Minute) }
	ia.analized = nil
	api.gets = nil
	if err := EjecutarFlujo(cfg, api, ia, st); err != nil {
		t.Fatalf("corrida 3: %v", err)
	}
	if len(ia.analized) != 1 || ia.analized[0] != "1001" {
		t.Fatalf("corrida 3 esperaba solo ticket 1001, obtuve %v", ia.analized)
	}
	if st.saved[1001].UltimaActividad != nuevaAct {
		t.Fatalf("ultima_actividad 1001 esperada %d, obtuve %d", nuevaAct, st.saved[1001].UltimaActividad)
	}
}

func TestEjecutarFlujoRetieneCursorAnteFalloParcial(t *testing.T) {
	baseTime := time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)
	origNow := nowFunc
	t.Cleanup(func() { nowFunc = origNow })
	nowFunc = func() time.Time { return baseTime }

	t1Act := baseTime.Add(-30 * time.Minute).Unix()
	t2Act := baseTime.Add(-10 * time.Minute).Unix()

	api := &fakeAPI{
		tickets: map[string]domain.TicketItem{
			"2001": makeTicket("2001", baseTime.Add(-30*24*time.Hour).Unix(), t1Act),
			"2002": makeTicket("2002", baseTime.Add(-30*24*time.Hour).Unix(), t2Act),
		},
		posts: map[string][]domain.TicketPost{},
	}
	ia := &fakeIA{failIDs: map[string]bool{"2002": true}}
	st := newFakeStore()
	cfg := &config.Config{Workers: 1}

	if err := EjecutarFlujo(cfg, api, ia, st); err != nil {
		t.Fatalf("corrida con fallo parcial no debe abortar: %v", err)
	}
	// 2001 se guardó, 2002 falló -> el cursor queda en t2Act-1 para reintentar 2002.
	if st.cursor != t2Act-1 {
		t.Fatalf("cursor esperado %d (t2Act-1), obtuve %d", t2Act-1, st.cursor)
	}

	// En la siguiente corrida se arregla IA: debe reintentar SOLO 2002 y omitir 2001.
	ia.failIDs = map[string]bool{}
	ia.analized = nil
	nowFunc = func() time.Time { return baseTime.Add(5 * time.Minute) }
	if err := EjecutarFlujo(cfg, api, ia, st); err != nil {
		t.Fatalf("reintento: %v", err)
	}
	if len(ia.analized) != 1 || ia.analized[0] != "2002" {
		t.Fatalf("esperaba reintentar solo 2002, obtuve %v", ia.analized)
	}
	if st.cursor != baseTime.Add(5*time.Minute).Unix() {
		t.Fatalf("cursor final esperado %d, obtuve %d", baseTime.Add(5*time.Minute).Unix(), st.cursor)
	}
}

func TestPeriodosCatchUpDivideAtrasoLargo(t *testing.T) {
	desde := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	hasta := time.Date(2026, 9, 10, 0, 0, 0, 0, time.UTC) // 40 días
	got := periodosCatchUp(desde, hasta, 15*24*time.Hour)
	if len(got) != 3 {
		t.Fatalf("esperaba 3 bloques, obtuve %d: %+v", len(got), got)
	}
	if !got[0][0].Equal(desde) || !got[0][1].Equal(desde.Add(15*24*time.Hour)) {
		t.Fatalf("bloque 0 inesperado: %+v", got[0])
	}
	if !got[1][0].Equal(desde.Add(15*24*time.Hour)) || !got[1][1].Equal(desde.Add(30*24*time.Hour)) {
		t.Fatalf("bloque 1 inesperado: %+v", got[1])
	}
	if !got[2][0].Equal(desde.Add(30*24*time.Hour)) || !got[2][1].IsZero() {
		t.Fatalf("último bloque debe quedar abierto (end=zero): %+v", got[2])
	}
}

func TestEjecutarFlujoSinCursorUsaTicketsInitialFrom(t *testing.T) {
	baseTime := time.Date(2024, 1, 25, 12, 0, 0, 0, time.UTC)
	origNow := nowFunc
	t.Cleanup(func() { nowFunc = origNow })
	nowFunc = func() time.Time { return baseTime }

	loc, err := time.LoadLocation("America/Puerto_Rico")
	if err != nil {
		t.Fatal(err)
	}
	expectedStart := time.Date(2024, 1, 1, 0, 0, 0, 0, loc)

	t1Act := expectedStart.Add(48 * time.Hour).Unix()
	api := &fakeAPI{
		tickets: map[string]domain.TicketItem{
			"3001": makeTicket("3001", t1Act, t1Act),
		},
		posts: map[string][]domain.TicketPost{},
	}
	ia := &fakeIA{}
	st := newFakeStore()
	cfg := &config.Config{
		Workers:            1,
		CronTZ:             "America/Puerto_Rico",
		TicketsInitialFrom: "2024-01-01",
	}

	if err := EjecutarFlujo(cfg, api, ia, st); err != nil {
		t.Fatalf("EjecutarFlujo: %v", err)
	}
	if len(api.calls) != 3 {
		t.Fatalf("esperaba 3 bloques de 10 días (24 días totales), obtuve %d", len(api.calls))
	}
	if !api.calls[0][0].Equal(expectedStart) {
		t.Fatalf("primer bloque debió iniciar en %s, inició en %s", expectedStart, api.calls[0][0])
	}
	if len(ia.analized) != 1 || ia.analized[0] != "3001" {
		t.Fatalf("esperaba analizar ticket 3001, obtuve %v", ia.analized)
	}
}
