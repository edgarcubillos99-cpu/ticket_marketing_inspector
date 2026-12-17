package store

import (
	"database/sql"
	"fmt"
	"log"
	"net"
	"strconv"
	"strings"
	"unicode/utf8"

	"agente_marketing/internal/config"
	"agente_marketing/internal/domain"
	"github.com/go-sql-driver/mysql"
)

type Store struct {
	db             *sql.DB
	table          string
	syncStateTable string
	socialTable    string
	adsTable       string
	gmbTable       string
	emailsTable    string
	websiteTable   string
}

func NewStore(cfg *config.Config) (*Store, error) {
	dbName := sanitizeTableName(cfg.MySQLDatabase)
	mc := mysql.NewConfig()
	mc.User = cfg.MySQLUser
	mc.Passwd = cfg.MySQLPassword
	mc.Net = "tcp"
	mc.Addr = net.JoinHostPort(cfg.MySQLHost, cfg.MySQLPort)
	mc.ParseTime = true
	mc.Params = map[string]string{
		"charset": "utf8mb4",
		"loc":     "America/Puerto_Rico",
	}
	if cfg.MySQLTLS != "" {
		mc.TLSConfig = cfg.MySQLTLS
	}

	if err := ensureDatabase(mc, dbName); err != nil {
		log.Printf("MySQL: aviso al verificar/crear base de datos %s: %v", dbName, err)
	}

	mc.DBName = dbName
	db, err := sql.Open("mysql", mc.FormatDSN())
	if err != nil {
		return nil, fmt.Errorf("abrir MySQL: %w", err)
	}
	db.SetMaxOpenConns(10)
	db.SetMaxIdleConns(5)

	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("conectar MySQL: %w", err)
	}

	store := &Store{
		db:             db,
		table:          sanitizeTableName(cfg.MySQLTable),
		syncStateTable: "tickets_sync_state",
		socialTable:    sanitizeTableName(cfg.MySQLTableSocial),
		adsTable:       sanitizeTableName(cfg.MySQLTableAds),
		gmbTable:       sanitizeTableName(cfg.MySQLTableMyBusiness),
		emailsTable:    sanitizeTableName(cfg.MySQLTableEmails),
		websiteTable:   sanitizeTableName(cfg.MySQLTableWebsite),
	}
	if store.socialTable == "tickets_osnet" {
		store.socialTable = "redes_sociales_metricas"
	}
	if store.adsTable == "tickets_osnet" {
		store.adsTable = "anuncios_metricas"
	}
	if store.gmbTable == "tickets_osnet" {
		store.gmbTable = "mybusiness_metricas"
	}
	if store.emailsTable == "tickets_osnet" {
		store.emailsTable = "emails_metricas"
	}
	if store.websiteTable == "tickets_osnet" {
		store.websiteTable = "website_metricas"
	}

	if err := store.ensureTable(); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := store.ensureSyncStateTable(); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := store.ensureSocialTable(); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := store.ensureAdsTable(); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := store.ensureGMBTable(); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := store.ensureEmailsTable(); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := store.ensureWebsiteTable(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return store, nil
}

func ensureDatabase(baseCfg *mysql.Config, dbName string) error {
	initCfg := *baseCfg
	initCfg.DBName = ""
	tmpDB, err := sql.Open("mysql", initCfg.FormatDSN())
	if err != nil {
		return err
	}
	defer tmpDB.Close()

	q := fmt.Sprintf("CREATE DATABASE IF NOT EXISTS `%s` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci", dbName)
	if _, err := tmpDB.Exec(q); err != nil {
		return err
	}
	log.Printf("MySQL: base de datos %s lista", dbName)
	return nil
}

func (s *Store) ensureTable() error {
	exists, err := s.tableExists(s.table)
	if err != nil {
		return err
	}
	if exists {
		log.Printf("MySQL: tabla %s encontrada", s.table)
		if err := s.ensureColumn(s.table, "ultima_actividad", "BIGINT DEFAULT NULL"); err != nil {
			return err
		}
		return s.ensureTableIndexes()
	}

	log.Printf("MySQL: tabla %s no existe, creándola...", s.table)
	q := fmt.Sprintf(`
CREATE TABLE %s (
  ticket_id INT NOT NULL,
  tipo_cliente VARCHAR(100) DEFAULT NULL,
  asunto TEXT,
  pueblo VARCHAR(100) DEFAULT NULL,
  fecha_hora DATETIME DEFAULT NULL,
  referred_by VARCHAR(100) DEFAULT NULL,
  estatus VARCHAR(50) DEFAULT NULL,
  motivo VARCHAR(255) DEFAULT NULL,
  plan_instalado VARCHAR(100) DEFAULT NULL,
  agente VARCHAR(100) DEFAULT NULL,
  ultima_actividad BIGINT DEFAULT NULL,
  PRIMARY KEY (ticket_id),
  KEY idx_tickets_fecha_hora (fecha_hora),
  KEY idx_tickets_fecha_estatus (fecha_hora, estatus),
  KEY idx_tickets_estatus_pueblo (estatus, pueblo),
  KEY idx_tickets_pueblo (pueblo),
  KEY idx_tickets_tipo_cliente (tipo_cliente),
  KEY idx_tickets_referred_by (referred_by),
  KEY idx_tickets_plan_instalado (plan_instalado),
  KEY idx_tickets_motivo (motivo),
  KEY idx_tickets_agente (agente),
  KEY idx_tickets_ultima_actividad (ultima_actividad)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci`, s.table)

	if _, err := s.db.Exec(q); err != nil {
		return fmt.Errorf("crear tabla %s: %w", s.table, err)
	}
	log.Printf("MySQL: tabla %s creada", s.table)
	return nil
}

func (s *Store) ensureSocialTable() error {
	exists, err := s.tableExists(s.socialTable)
	if err != nil {
		return err
	}
	if exists {
		log.Printf("MySQL: tabla %s encontrada", s.socialTable)
		return s.ensureIndex(s.socialTable, "idx_social_mes", "(mes)")
	}

	log.Printf("MySQL: tabla %s no existe, creándola...", s.socialTable)
	q := fmt.Sprintf(`
CREATE TABLE %s (
  id BIGINT NOT NULL AUTO_INCREMENT,
  plataforma VARCHAR(50) NOT NULL,
  mes DATE NOT NULL,
  alcance BIGINT NOT NULL DEFAULT 0,
  likes_reacciones BIGINT NOT NULL DEFAULT 0,
  comentarios BIGINT NOT NULL DEFAULT 0,
  compartir BIGINT NOT NULL DEFAULT 0,
  total_interacciones BIGINT NOT NULL DEFAULT 0,
  seguidores_netos BIGINT NOT NULL DEFAULT 0,
  total_seguidores BIGINT NOT NULL DEFAULT 0,
  actualizado_en DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (id),
  UNIQUE KEY uk_plataforma_mes (plataforma, mes),
  KEY idx_social_mes (mes)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci`, s.socialTable)

	if _, err := s.db.Exec(q); err != nil {
		return fmt.Errorf("crear tabla %s: %w", s.socialTable, err)
	}
	log.Printf("MySQL: tabla %s creada", s.socialTable)
	return nil
}

func (s *Store) ensureAdsTable() error {
	exists, err := s.tableExists(s.adsTable)
	if err != nil {
		return err
	}
	if exists {
		log.Printf("MySQL: tabla %s encontrada", s.adsTable)
		for _, idx := range [][2]string{
			{"idx_ads_mes", "(mes)"},
			{"idx_ads_plataforma_mes", "(plataforma, mes)"},
			{"idx_ads_cliente_mes", "(tipo_cliente, mes)"},
			{"idx_ads_tipo_resultado", "(tipo_resultado)"},
		} {
			if err := s.ensureIndex(s.adsTable, idx[0], idx[1]); err != nil {
				return err
			}
		}
		return nil
	}

	log.Printf("MySQL: tabla %s no existe, creándola...", s.adsTable)
	q := fmt.Sprintf(`
CREATE TABLE %s (
  id BIGINT NOT NULL AUTO_INCREMENT,
  plataforma VARCHAR(50) NOT NULL,
  tipo_cliente VARCHAR(50) NOT NULL,
  mes DATE NOT NULL,
  tipo_resultado VARCHAR(100) NOT NULL,
  resultado BIGINT NOT NULL DEFAULT 0,
  inversion DECIMAL(14,2) NOT NULL DEFAULT 0.00,
  actualizado_en DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (id),
  UNIQUE KEY uk_ads_plataforma_cliente_mes_resultado (plataforma, tipo_cliente, mes, tipo_resultado),
  KEY idx_ads_mes (mes),
  KEY idx_ads_plataforma_mes (plataforma, mes),
  KEY idx_ads_cliente_mes (tipo_cliente, mes),
  KEY idx_ads_tipo_resultado (tipo_resultado)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci`, s.adsTable)

	if _, err := s.db.Exec(q); err != nil {
		return fmt.Errorf("crear tabla %s: %w", s.adsTable, err)
	}
	log.Printf("MySQL: tabla %s creada", s.adsTable)
	return nil
}

func (s *Store) ensureGMBTable() error {
	exists, err := s.tableExists(s.gmbTable)
	if err != nil {
		return err
	}
	if exists {
		log.Printf("MySQL: tabla %s encontrada", s.gmbTable)
		return s.ensureIndex(s.gmbTable, "idx_gmb_mes", "(mes)")
	}

	log.Printf("MySQL: tabla %s no existe, creándola...", s.gmbTable)
	q := fmt.Sprintf(`
CREATE TABLE %s (
  id BIGINT NOT NULL AUTO_INCREMENT,
  sede VARCHAR(100) NOT NULL,
  mes DATE NOT NULL,
  vistas BIGINT NOT NULL DEFAULT 0,
  mensajes BIGINT NOT NULL DEFAULT 0,
  llamadas BIGINT NOT NULL DEFAULT 0,
  como_llegar BIGINT NOT NULL DEFAULT 0,
  ir_al_sitio_web BIGINT NOT NULL DEFAULT 0,
  interacciones_totales BIGINT NOT NULL DEFAULT 0,
  actualizado_en DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (id),
  UNIQUE KEY uk_gmb_sede_mes (sede, mes),
  KEY idx_gmb_mes (mes)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci`, s.gmbTable)

	if _, err := s.db.Exec(q); err != nil {
		return fmt.Errorf("crear tabla %s: %w", s.gmbTable, err)
	}
	log.Printf("MySQL: tabla %s creada", s.gmbTable)
	return nil
}

func (s *Store) ensureEmailsTable() error {
	exists, err := s.tableExists(s.emailsTable)
	if err != nil {
		return err
	}
	if exists {
		log.Printf("MySQL: tabla %s encontrada", s.emailsTable)
		for _, idx := range [][2]string{
			{"idx_emails_mes", "(mes)"},
			{"idx_emails_cliente_mes", "(tipo_cliente, mes)"},
		} {
			if err := s.ensureIndex(s.emailsTable, idx[0], idx[1]); err != nil {
				return err
			}
		}
		return nil
	}

	log.Printf("MySQL: tabla %s no existe, creándola...", s.emailsTable)
	q := fmt.Sprintf(`
CREATE TABLE %s (
  id BIGINT NOT NULL AUTO_INCREMENT,
  tipo VARCHAR(100) NOT NULL,
  tipo_cliente VARCHAR(50) NOT NULL,
  mes DATE NOT NULL,
  cantidad BIGINT NOT NULL DEFAULT 0,
  actualizado_en DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (id),
  UNIQUE KEY uk_emails_tipo_cliente_mes (tipo, tipo_cliente, mes),
  KEY idx_emails_mes (mes),
  KEY idx_emails_cliente_mes (tipo_cliente, mes)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci`, s.emailsTable)

	if _, err := s.db.Exec(q); err != nil {
		return fmt.Errorf("crear tabla %s: %w", s.emailsTable, err)
	}
	log.Printf("MySQL: tabla %s creada", s.emailsTable)
	return nil
}

func (s *Store) ensureWebsiteTable() error {
	exists, err := s.tableExists(s.websiteTable)
	if err != nil {
		return err
	}
	if exists {
		log.Printf("MySQL: tabla %s encontrada", s.websiteTable)
		for _, idx := range [][2]string{
			{"idx_website_mes", "(mes)"},
			{"idx_website_sitio_mes", "(sitio, mes)"},
		} {
			if err := s.ensureIndex(s.websiteTable, idx[0], idx[1]); err != nil {
				return err
			}
		}
		return nil
	}

	log.Printf("MySQL: tabla %s no existe, creándola...", s.websiteTable)
	q := fmt.Sprintf(`
CREATE TABLE %s (
  id BIGINT NOT NULL AUTO_INCREMENT,
  sitio VARCHAR(100) NOT NULL,
  indicador VARCHAR(50) NOT NULL,
  mes DATE NOT NULL,
  cantidad BIGINT NOT NULL DEFAULT 0,
  actualizado_en DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (id),
  UNIQUE KEY uk_website_sitio_indicador_mes (sitio, indicador, mes),
  KEY idx_website_mes (mes),
  KEY idx_website_sitio_mes (sitio, mes)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci`, s.websiteTable)

	if _, err := s.db.Exec(q); err != nil {
		return fmt.Errorf("crear tabla %s: %w", s.websiteTable, err)
	}
	log.Printf("MySQL: tabla %s creada", s.websiteTable)
	return nil
}

func (s *Store) ensureSyncStateTable() error {
	exists, err := s.tableExists(s.syncStateTable)
	if err != nil {
		return err
	}
	if exists {
		log.Printf("MySQL: tabla %s encontrada", s.syncStateTable)
		return nil
	}

	log.Printf("MySQL: tabla %s no existe, creándola...", s.syncStateTable)
	q := fmt.Sprintf(`
CREATE TABLE %s (
  sync_key VARCHAR(64) NOT NULL,
  last_activity_ts BIGINT NOT NULL DEFAULT 0,
  actualizado_en DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (sync_key)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci`, s.syncStateTable)

	if _, err := s.db.Exec(q); err != nil {
		return fmt.Errorf("crear tabla %s: %w", s.syncStateTable, err)
	}
	log.Printf("MySQL: tabla %s creada", s.syncStateTable)
	return nil
}

func (s *Store) ensureColumn(table, columnName, columnDDL string) error {
	var name string
	err := s.db.QueryRow(`
SELECT COLUMN_NAME
FROM information_schema.COLUMNS
WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ? AND COLUMN_NAME = ?
LIMIT 1`, table, columnName).Scan(&name)
	if err == nil {
		return nil
	}
	if err != sql.ErrNoRows {
		return fmt.Errorf("verificar columna %s.%s: %w", table, columnName, err)
	}
	q := fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s", table, columnName, columnDDL)
	if _, err := s.db.Exec(q); err != nil {
		return fmt.Errorf("agregar columna %s en %s: %w", columnName, table, err)
	}
	log.Printf("MySQL: columna %s agregada en %s", columnName, table)
	return nil
}

func (s *Store) ensureTableIndexes() error {
	indexes := [][2]string{
		{"idx_tickets_fecha_hora", "(fecha_hora)"},
		{"idx_tickets_fecha_estatus", "(fecha_hora, estatus)"},
		{"idx_tickets_estatus_pueblo", "(estatus, pueblo)"},
		{"idx_tickets_pueblo", "(pueblo)"},
		{"idx_tickets_tipo_cliente", "(tipo_cliente)"},
		{"idx_tickets_referred_by", "(referred_by)"},
		{"idx_tickets_plan_instalado", "(plan_instalado)"},
		{"idx_tickets_motivo", "(motivo)"},
		{"idx_tickets_agente", "(agente)"},
		{"idx_tickets_ultima_actividad", "(ultima_actividad)"},
	}
	for _, idx := range indexes {
		if err := s.ensureIndex(s.table, idx[0], idx[1]); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) ensureIndex(table, indexName, colsDDL string) error {
	var name string
	err := s.db.QueryRow(`
SELECT INDEX_NAME
FROM information_schema.STATISTICS
WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ? AND INDEX_NAME = ?
LIMIT 1`, table, indexName).Scan(&name)
	if err == nil {
		return nil
	}
	if err != sql.ErrNoRows {
		return fmt.Errorf("verificar índice %s.%s: %w", table, indexName, err)
	}
	q := fmt.Sprintf("CREATE INDEX %s ON %s %s", indexName, table, colsDDL)
	if _, err := s.db.Exec(q); err != nil {
		return fmt.Errorf("crear índice %s en %s: %w", indexName, table, err)
	}
	log.Printf("MySQL: índice %s creado en %s", indexName, table)
	return nil
}

func (s *Store) tableExists(table string) (bool, error) {
	var name string
	err := s.db.QueryRow(`
SELECT TABLE_NAME
FROM information_schema.TABLES
WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ?
LIMIT 1`, table).Scan(&name)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("verificar tabla %s: %w", table, err)
	}
	return true, nil
}

func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

const syncKeyUbersmithTickets = "ubersmith_tickets"

func (s *Store) ObtenerCursorTickets() (int64, error) {
	var ts int64
	err := s.db.QueryRow(
		fmt.Sprintf("SELECT last_activity_ts FROM %s WHERE sync_key = ?", s.syncStateTable),
		syncKeyUbersmithTickets,
	).Scan(&ts)
	if err == nil && ts > 0 {
		return ts, nil
	}
	if err != nil && err != sql.ErrNoRows {
		return 0, fmt.Errorf("leer cursor tickets: %w", err)
	}

	var maxAct sql.NullInt64
	err = s.db.QueryRow(
		fmt.Sprintf("SELECT MAX(ultima_actividad) FROM %s", s.table),
	).Scan(&maxAct)
	if err != nil {
		return 0, fmt.Errorf("leer max ultima_actividad: %w", err)
	}
	if maxAct.Valid && maxAct.Int64 > 0 {
		return maxAct.Int64, nil
	}
	return 0, nil
}

func (s *Store) GuardarCursorTickets(ts int64) error {
	if ts <= 0 {
		return nil
	}
	q := fmt.Sprintf(`
INSERT INTO %s (sync_key, last_activity_ts)
VALUES (?, ?)
ON DUPLICATE KEY UPDATE
  last_activity_ts = GREATEST(last_activity_ts, VALUES(last_activity_ts))`, s.syncStateTable)
	if _, err := s.db.Exec(q, syncKeyUbersmithTickets, ts); err != nil {
		return fmt.Errorf("guardar cursor tickets (%d): %w", ts, err)
	}
	return nil
}

// ObtenerUltimaActividadTickets devuelve ticket_id -> ultima_actividad para los IDs solicitados.
// Los tickets que no existen en BD o tienen ultima_actividad NULL no aparecen en el mapa (o valen 0).
func (s *Store) ObtenerUltimaActividadTickets(ids []int64) (map[int64]int64, error) {
	out := make(map[int64]int64, len(ids))
	if len(ids) == 0 {
		return out, nil
	}

	const batchSize = 500
	for start := 0; start < len(ids); start += batchSize {
		end := start + batchSize
		if end > len(ids) {
			end = len(ids)
		}
		batch := ids[start:end]

		placeholders := strings.Repeat("?,", len(batch))
		placeholders = placeholders[:len(placeholders)-1]
		args := make([]any, len(batch))
		for i, id := range batch {
			args[i] = id
		}

		q := fmt.Sprintf("SELECT ticket_id, ultima_actividad FROM %s WHERE ticket_id IN (%s)", s.table, placeholders)
		rows, err := s.db.Query(q, args...)
		if err != nil {
			return nil, fmt.Errorf("consultar ultima_actividad: %w", err)
		}
		for rows.Next() {
			var id int64
			var act sql.NullInt64
			if err := rows.Scan(&id, &act); err != nil {
				_ = rows.Close()
				return nil, fmt.Errorf("escanear ultima_actividad: %w", err)
			}
			if act.Valid && act.Int64 > 0 {
				out[id] = act.Int64
			}
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("iterar ultima_actividad: %w", err)
		}
		_ = rows.Close()
	}
	return out, nil
}

func (s *Store) UpsertTicket(t domain.TicketNormalizado) error {
	ticketID, err := strconv.ParseInt(strings.TrimSpace(t.TicketID), 10, 64)
	if err != nil || ticketID == 0 {
		return fmt.Errorf("ticket_id inválido %q", t.TicketID)
	}

	var ultimaAct any
	if t.UltimaActividad > 0 {
		ultimaAct = t.UltimaActividad
	}

	q := fmt.Sprintf(`
INSERT INTO %s (
  ticket_id, tipo_cliente, asunto, pueblo, fecha_hora,
  referred_by, estatus, motivo, plan_instalado, agente, ultima_actividad
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON DUPLICATE KEY UPDATE
  tipo_cliente = VALUES(tipo_cliente),
  asunto = VALUES(asunto),
  pueblo = VALUES(pueblo),
  fecha_hora = VALUES(fecha_hora),
  referred_by = VALUES(referred_by),
  estatus = VALUES(estatus),
  motivo = VALUES(motivo),
  plan_instalado = VALUES(plan_instalado),
  agente = VALUES(agente),
  ultima_actividad = COALESCE(VALUES(ultima_actividad), ultima_actividad)`, s.table)

	_, err = s.db.Exec(q,
		ticketID,
		nullSiVacio(recortarRunes(t.TipoCliente, 100)),
		nullSiVacio(t.Subject),
		nullSiVacio(recortarRunes(t.Pueblo, 100)),
		nullSiVacio(strings.TrimSpace(t.FechaHora)),
		nullSiVacio(recortarRunes(t.ReferredBy, 100)),
		nullSiVacio(recortarRunes(t.Estatus, 50)),
		nullSiVacio(recortarRunes(t.MotivoNoInst, 255)),
		nullSiVacio(recortarRunes(t.PlanInstalado, 100)),
		nullSiVacio(recortarRunes(t.Agente, 100)),
		ultimaAct,
	)
	if err != nil {
		return fmt.Errorf("upsert ticket %d: %w", ticketID, err)
	}
	return nil
}

func (s *Store) UpsertMetricaSocial(m domain.MetricaRedSocial) error {
	if strings.TrimSpace(m.Plataforma) == "" || m.Mes.IsZero() {
		return fmt.Errorf("metrica social incompleta: plataforma/mes requeridos")
	}
	mes := m.Mes.Format("2006-01-02")

	q := fmt.Sprintf(`
INSERT INTO %s (
  plataforma, mes, alcance, likes_reacciones, comentarios, compartir,
  total_interacciones, seguidores_netos, total_seguidores
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
ON DUPLICATE KEY UPDATE
  alcance = VALUES(alcance),
  likes_reacciones = VALUES(likes_reacciones),
  comentarios = VALUES(comentarios),
  compartir = VALUES(compartir),
  total_interacciones = VALUES(total_interacciones),
  seguidores_netos = VALUES(seguidores_netos),
  total_seguidores = VALUES(total_seguidores)`, s.socialTable)

	_, err := s.db.Exec(q,
		recortarRunes(m.Plataforma, 50),
		mes,
		m.Alcance,
		m.LikesReacciones,
		m.Comentarios,
		m.Compartir,
		m.TotalInteracciones,
		m.SeguidoresNetos,
		m.TotalSeguidores,
	)
	if err != nil {
		return fmt.Errorf("upsert social %s %s: %w", m.Plataforma, mes, err)
	}
	return nil
}

func (s *Store) UpsertMetricaAnuncio(m domain.MetricaAnuncio) error {
	if strings.TrimSpace(m.Plataforma) == "" || strings.TrimSpace(m.TipoCliente) == "" ||
		strings.TrimSpace(m.TipoResultado) == "" || m.Mes.IsZero() {
		return fmt.Errorf("metrica anuncio incompleta: plataforma/tipo_cliente/mes/tipo_resultado requeridos")
	}
	mes := m.Mes.Format("2006-01-02")

	q := fmt.Sprintf(`
INSERT INTO %s (
  plataforma, tipo_cliente, mes, tipo_resultado, resultado, inversion
) VALUES (?, ?, ?, ?, ?, ?)
ON DUPLICATE KEY UPDATE
  resultado = VALUES(resultado),
  inversion = VALUES(inversion)`, s.adsTable)

	_, err := s.db.Exec(q,
		recortarRunes(m.Plataforma, 50),
		recortarRunes(m.TipoCliente, 50),
		mes,
		recortarRunes(m.TipoResultado, 100),
		m.Resultado,
		m.Inversion,
	)
	if err != nil {
		return fmt.Errorf("upsert ads %s %s %s: %w", m.Plataforma, m.TipoCliente, mes, err)
	}
	return nil
}

func (s *Store) UpsertMetricaMyBusiness(m domain.MetricaMyBusiness) error {
	if strings.TrimSpace(m.Sede) == "" || m.Mes.IsZero() {
		return fmt.Errorf("metrica mybusiness incompleta: sede/mes requeridos")
	}
	mes := m.Mes.Format("2006-01-02")

	q := fmt.Sprintf(`
INSERT INTO %s (
  sede, mes, vistas, mensajes, llamadas, como_llegar, ir_al_sitio_web, interacciones_totales
) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
ON DUPLICATE KEY UPDATE
  vistas = VALUES(vistas),
  mensajes = VALUES(mensajes),
  llamadas = VALUES(llamadas),
  como_llegar = VALUES(como_llegar),
  ir_al_sitio_web = VALUES(ir_al_sitio_web),
  interacciones_totales = VALUES(interacciones_totales)`, s.gmbTable)

	_, err := s.db.Exec(q,
		recortarRunes(m.Sede, 100),
		mes,
		m.Vistas,
		m.Mensajes,
		m.Llamadas,
		m.ComoLlegar,
		m.IrAlSitioWeb,
		m.InteraccionesTotales,
	)
	if err != nil {
		return fmt.Errorf("upsert mybusiness %s %s: %w", m.Sede, mes, err)
	}
	return nil
}

func (s *Store) UpsertMetricaEmail(m domain.MetricaEmail) error {
	if strings.TrimSpace(m.Tipo) == "" || strings.TrimSpace(m.TipoCliente) == "" || m.Mes.IsZero() {
		return fmt.Errorf("metrica email incompleta: tipo/tipo_cliente/mes requeridos")
	}
	mes := m.Mes.Format("2006-01-02")

	q := fmt.Sprintf(`
INSERT INTO %s (
  tipo, tipo_cliente, mes, cantidad
) VALUES (?, ?, ?, ?)
ON DUPLICATE KEY UPDATE
  cantidad = VALUES(cantidad)`, s.emailsTable)

	_, err := s.db.Exec(q,
		recortarRunes(m.Tipo, 100),
		recortarRunes(m.TipoCliente, 50),
		mes,
		m.Cantidad,
	)
	if err != nil {
		return fmt.Errorf("upsert email %s %s %s: %w", m.Tipo, m.TipoCliente, mes, err)
	}
	return nil
}

func (s *Store) UpsertMetricaWebsite(m domain.MetricaWebsite) error {
	if strings.TrimSpace(m.Sitio) == "" || strings.TrimSpace(m.Indicador) == "" || m.Mes.IsZero() {
		return fmt.Errorf("metrica website incompleta: sitio/indicador/mes requeridos")
	}
	mes := m.Mes.Format("2006-01-02")

	q := fmt.Sprintf(`
INSERT INTO %s (
  sitio, indicador, mes, cantidad
) VALUES (?, ?, ?, ?)
ON DUPLICATE KEY UPDATE
  cantidad = VALUES(cantidad)`, s.websiteTable)

	_, err := s.db.Exec(q,
		recortarRunes(m.Sitio, 100),
		recortarRunes(m.Indicador, 50),
		mes,
		m.Cantidad,
	)
	if err != nil {
		return fmt.Errorf("upsert website %s %s %s: %w", m.Sitio, m.Indicador, mes, err)
	}
	return nil
}

func nullSiVacio(s string) any {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return s
}

func recortarRunes(s string, max int) string {
	s = strings.TrimSpace(s)
	if max <= 0 || utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max])
}

func sanitizeTableName(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return "tickets_osnet"
	}
	var b strings.Builder
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "tickets_osnet"
	}
	return b.String()
}
