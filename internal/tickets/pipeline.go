package tickets

import (
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"agente_marketing/internal/config"
	"agente_marketing/internal/domain"
)

const (
	defaultLookbackInicial = 7 * 24 * time.Hour
	syncOverlap            = 5 * time.Minute
	maxCatchUpVentana      = 10 * 24 * time.Hour
)

// nowFunc permite inyectar el reloj en tests.
var nowFunc = time.Now

type TicketAPI interface {
	ListarTicketsEnRango(begin, end time.Time) (map[string]domain.TicketItem, error)
	ObtenerTicket(ticketID string) (*domain.TicketItem, error)
	ListarPosts(ticketID string) ([]domain.TicketPost, error)
}

type TicketAnalizador interface {
	Analizar(ticket domain.TicketNormalizado) (domain.TicketNormalizado, error)
}

type TicketStore interface {
	ObtenerCursorTickets() (int64, error)
	GuardarCursorTickets(ts int64) error
	ObtenerUltimaActividadTickets(ids []int64) (map[int64]int64, error)
	UpsertTicket(t domain.TicketNormalizado) error
}

type SyncOptions struct {
	// Force re-analiza tickets aunque su timestamp de actividad no haya cambiado.
	Force bool
}

type resultadoBloque struct {
	ok            int
	fail          int
	omitidos      int
	maxListaAct   int64
	minFailedAct  int64
	tieneFailSinA bool
}

func EjecutarBackfill(cfg *config.Config, api TicketAPI, ia TicketAnalizador, db TicketStore) error {
	return EjecutarBackfillConOpciones(cfg, api, ia, db, SyncOptions{})
}

func EjecutarBackfillConOpciones(cfg *config.Config, api TicketAPI, ia TicketAnalizador, db TicketStore, opts SyncOptions) error {
	loc, err := time.LoadLocation(cfg.CronTZ)
	if err != nil {
		return fmt.Errorf("zona horaria %s: %w", cfg.CronTZ, err)
	}

	desde, err := time.ParseInLocation("2006-01-02", cfg.BackfillFrom, loc)
	if err != nil {
		return fmt.Errorf("BACKFILL_FROM %q: usa YYYY-MM-DD", cfg.BackfillFrom)
	}

	hasta := nowFunc().In(loc)
	periodos := periodosMensuales(desde, hasta, loc)
	log.Printf("Backfill: %d periodos de %s a %s (%s) force=%t",
		len(periodos), desde.Format("2006-01-02"), hasta.Format("2006-01-02 15:04:05"), loc, opts.Force)

	okTotal, failTotal, omitidosTotal := 0, 0, 0
	var maxActGlobal int64
	for i, p := range periodos {
		log.Printf("Periodo %d/%d: %s → %s", i+1, len(periodos),
			p[0].Format("2006-01-02 15:04:05"), p[1].Format("2006-01-02 15:04:05"))
		res, err := procesarRango(cfg, api, ia, db, p[0], p[1], opts)
		if err != nil {
			return fmt.Errorf("periodo %s: %w", p[0].Format("2006-01"), err)
		}
		okTotal += res.ok
		failTotal += res.fail
		omitidosTotal += res.omitidos
		if res.maxListaAct > maxActGlobal {
			maxActGlobal = res.maxListaAct
		}
	}

	if failTotal == 0 {
		cursor := hasta.Unix()
		if maxActGlobal > cursor {
			cursor = maxActGlobal
		}
		if err := db.GuardarCursorTickets(cursor); err != nil {
			log.Printf("aviso: no se pudo guardar cursor tras backfill: %v", err)
		}
	}

	log.Printf("Backfill completado. OK=%d omitidos=%d errores=%d", okTotal, omitidosTotal, failTotal)
	return nil
}

func EjecutarFlujo(cfg *config.Config, api TicketAPI, ia TicketAnalizador, db TicketStore) error {
	return EjecutarFlujoConOpciones(cfg, api, ia, db, SyncOptions{})
}

func EjecutarFlujoConOpciones(cfg *config.Config, api TicketAPI, ia TicketAnalizador, db TicketStore, opts SyncOptions) error {
	now := nowFunc()
	cursorActual, err := db.ObtenerCursorTickets()
	if err != nil {
		return fmt.Errorf("obtener cursor tickets: %w", err)
	}

	var desde time.Time
	if cursorActual > 0 {
		desde = time.Unix(cursorActual, 0).Add(-syncOverlap)
		if desde.After(now) {
			desde = now.Add(-syncOverlap)
		}
		log.Printf("Nodo 2: consultando tickets con actividad desde cursor %s (con margen %s → %s)",
			time.Unix(cursorActual, 0).Format(time.RFC3339), syncOverlap, desde.Format(time.RFC3339))
	} else {
		desde = resolverFechaInicial(cfg, now)
		log.Printf("Nodo 2: sin cursor previo; consultando tickets con actividad desde %s",
			desde.Format(time.RFC3339))
	}

	bloques := periodosCatchUp(desde, now, maxCatchUpVentana)
	if len(bloques) > 1 {
		log.Printf("Sincronización incremental en %d bloques de hasta %s para cubrir atraso acumulado",
			len(bloques), maxCatchUpVentana)
	}

	okTotal, omitidosTotal, failTotal := 0, 0, 0
	for i, b := range bloques {
		consultaInicio := nowFunc()
		if len(bloques) > 1 {
			finLabel := "ahora"
			if !b[1].IsZero() {
				finLabel = b[1].Format(time.RFC3339)
			}
			log.Printf("Bloque %d/%d: %s → %s", i+1, len(bloques), b[0].Format(time.RFC3339), finLabel)
		}

		res, err := procesarRango(cfg, api, ia, db, b[0], b[1], opts)
		if err != nil {
			return err
		}
		okTotal += res.ok
		omitidosTotal += res.omitidos
		failTotal += res.fail

		proximoCursor := calcularProximoCursor(cursorActual, b[1], consultaInicio, res)
		if proximoCursor > cursorActual {
			if err := db.GuardarCursorTickets(proximoCursor); err != nil {
				return fmt.Errorf("guardar cursor tickets: %w", err)
			}
			cursorActual = proximoCursor
		}

		if res.fail > 0 {
			log.Printf("Hubo %d error(es) en el bloque; el cursor queda retenido en %s para reintentar en la próxima corrida",
				res.fail, time.Unix(cursorActual, 0).Format(time.RFC3339))
			break
		}
	}

	log.Printf("Sincronización tickets finalizada. revisados_OK=%d omitidos_sin_cambios=%d errores=%d cursor=%s",
		okTotal, omitidosTotal, failTotal, time.Unix(cursorActual, 0).Format(time.RFC3339))
	return nil
}

func resolverFechaInicial(cfg *config.Config, now time.Time) time.Time {
	if cfg != nil {
		raw := strings.TrimSpace(cfg.TicketsInitialFrom)
		if raw == "" {
			raw = strings.TrimSpace(cfg.BackfillFrom)
		}
		if raw != "" {
			loc := time.UTC
			if tz := strings.TrimSpace(cfg.CronTZ); tz != "" {
				if loaded, err := time.LoadLocation(tz); err == nil {
					loc = loaded
				}
			}
			if parsed, err := time.ParseInLocation("2006-01-02", raw, loc); err == nil {
				if parsed.Before(now) {
					return parsed
				}
				return now.Add(-defaultLookbackInicial)
			}
			log.Printf("aviso: TICKETS_INITIAL_FROM=%q inválido (usa YYYY-MM-DD); usando últimos 7 días", raw)
		}
	}
	return now.Add(-defaultLookbackInicial)
}

func procesarRango(cfg *config.Config, api TicketAPI, ia TicketAnalizador, db TicketStore, begin, end time.Time, opts SyncOptions) (resultadoBloque, error) {
	ticketsRaw, err := api.ListarTicketsEnRango(begin, end)
	if err != nil {
		return resultadoBloque{}, fmt.Errorf("ticket_list: %w", err)
	}
	return procesarTickets(cfg, api, ia, db, ticketsRaw, opts)
}

func procesarTickets(cfg *config.Config, api TicketAPI, ia TicketAnalizador, db TicketStore, ticketsRaw map[string]domain.TicketItem, opts SyncOptions) (resultadoBloque, error) {
	log.Printf("API devolvió %d tickets", len(ticketsRaw))

	var res resultadoBloque
	for _, t := range ticketsRaw {
		if act := parseUnixTS(t.Activity.String()); act > res.maxListaAct {
			res.maxListaAct = act
		}
	}

	items := filtrarTicketsValidos(ticketsRaw)
	log.Printf("Nodo 3: %d tickets válidos (Solicitud Nueva + Residencial, sin test/FX)", len(items))
	if len(items) == 0 {
		log.Println("No hay tickets válidos para procesar")
		return res, nil
	}

	pendientes, omitidos, err := filtrarTicketsConActividadNueva(db, items, opts.Force)
	if err != nil {
		return res, fmt.Errorf("consultar actividad previa: %w", err)
	}
	res.omitidos = omitidos
	log.Printf("Actividad incremental: %d con actividad nueva para revisar, %d omitidos sin cambios",
		len(pendientes), omitidos)
	if len(pendientes) == 0 {
		return res, nil
	}

	jobs := make(chan domain.TicketItem, len(pendientes))
	var wg sync.WaitGroup
	var mu sync.Mutex

	workers := cfg.Workers
	if workers < 1 {
		workers = 1
	}
	if workers > len(pendientes) {
		workers = len(pendientes)
	}
	log.Printf("Nodo 4: procesando %d tickets con %d workers", len(pendientes), workers)

	for w := 1; w <= workers; w++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for ticket := range jobs {
				if err := procesarTicket(id, api, ia, db, ticket); err != nil {
					log.Printf("[worker %d] ticket %s: %v", id, ticket.TicketID.String(), err)
					act := parseUnixTS(ticket.Activity.String())
					mu.Lock()
					res.fail++
					if act == 0 {
						res.tieneFailSinA = true
					} else if res.minFailedAct == 0 || act < res.minFailedAct {
						res.minFailedAct = act
					}
					mu.Unlock()
					continue
				}
				mu.Lock()
				res.ok++
				mu.Unlock()
			}
		}(w)
	}

	for _, t := range pendientes {
		jobs <- t
	}
	close(jobs)
	wg.Wait()

	log.Printf("Bloque completado. OK=%d omitidos=%d errores=%d", res.ok, res.omitidos, res.fail)
	return res, nil
}

// filtrarTicketsConActividadNueva conserva solo los tickets que aún no están en BD,
// los que no tienen ultima_actividad registrada (legacy), o los que reportan un
// timestamp `activity` mayor al guardado.
func filtrarTicketsConActividadNueva(db TicketStore, items []domain.TicketItem, force bool) (pendientes []domain.TicketItem, omitidos int, err error) {
	if force || len(items) == 0 {
		return items, 0, nil
	}

	ids := make([]int64, 0, len(items))
	for _, it := range items {
		if id, parseErr := strconv.ParseInt(strings.TrimSpace(it.TicketID.String()), 10, 64); parseErr == nil && id > 0 {
			ids = append(ids, id)
		}
	}

	guardadas, err := db.ObtenerUltimaActividadTickets(ids)
	if err != nil {
		return nil, 0, err
	}

	pendientes = make([]domain.TicketItem, 0, len(items))
	for _, it := range items {
		id, parseErr := strconv.ParseInt(strings.TrimSpace(it.TicketID.String()), 10, 64)
		if parseErr != nil || id <= 0 {
			pendientes = append(pendientes, it)
			continue
		}
		storedAct := guardadas[id]
		itemAct := parseUnixTS(it.Activity.String())

		if storedAct > 0 && itemAct > 0 && itemAct <= storedAct {
			omitidos++
			continue
		}
		pendientes = append(pendientes, it)
	}
	return pendientes, omitidos, nil
}

// calcularProximoCursor decide hasta qué timestamp puede avanzar el cursor sin
// saltar ningún ticket que haya fallado.
func calcularProximoCursor(cursorActual int64, bloqueEnd, consultaInicio time.Time, res resultadoBloque) int64 {
	if res.fail > 0 {
		if res.tieneFailSinA || res.minFailedAct <= 0 {
			return cursorActual
		}
		seguro := res.minFailedAct - 1
		if seguro > cursorActual {
			return seguro
		}
		return cursorActual
	}

	if !bloqueEnd.IsZero() {
		if bloqueEnd.Unix() > cursorActual {
			return bloqueEnd.Unix()
		}
		return cursorActual
	}

	candidato := consultaInicio.Unix()
	if res.maxListaAct > candidato {
		candidato = res.maxListaAct
	}
	if candidato > cursorActual {
		return candidato
	}
	return cursorActual
}

func procesarTicket(workerID int, api TicketAPI, ia TicketAnalizador, db TicketStore, item domain.TicketItem) error {
	ticketID := item.TicketID.String()
	log.Printf("[worker %d] ticket %s: nodo 5+6 (get + posts)", workerID, ticketID)

	meta, err := api.ObtenerTicket(ticketID)
	if err != nil {
		return fmt.Errorf("ticket_get: %w", err)
	}
	posts, err := api.ListarPosts(ticketID)
	if err != nil {
		return fmt.Errorf("ticket_post_list: %w", err)
	}

	normalizado := normalizarTicket(meta, posts)
	if listAct := parseUnixTS(item.Activity.String()); listAct > normalizado.UltimaActividad {
		normalizado.UltimaActividad = listAct
	}

	log.Printf("[worker %d] ticket %s: nodo 8 (IA)", workerID, ticketID)
	analizado, err := ia.Analizar(normalizado)
	if err != nil {
		return fmt.Errorf("ia: %w", err)
	}
	analizado.TicketID = ticketID
	analizado.UltimaActividad = normalizado.UltimaActividad

	if err := db.UpsertTicket(analizado); err != nil {
		return fmt.Errorf("mysql: %w", err)
	}
	log.Printf("[worker %d] ticket %s guardado (%s / %s / act=%d)",
		workerID, ticketID, analizado.Estatus, analizado.Pueblo, analizado.UltimaActividad)
	return nil
}
