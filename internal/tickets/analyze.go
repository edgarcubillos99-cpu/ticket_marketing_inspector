package tickets

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"agente_marketing/internal/config"
	"agente_marketing/internal/domain"
	"github.com/sashabaranov/go-openai"
)

const (
	EstatusInstalada   = "Instalada"
	EstatusNoInstalada = "No Instalada"
	EstatusEnEspera    = "En espera"
)

var motivosNoInstaladaOficiales = []string{
	"Quiere es fibra óptica",
	"Quería Internet con TV",
	"Tiene deuda pendiente",
	"Tiene contrato con otra compañía",
	"Se va de viaje",
	"Se va a mudar",
	"Se fue con otra compañía",
	"No tiene el dinero",
	"No puede instalar antena",
	"No LOSS (Residencial Público)",
	"No le da la velocidad que Quiere",
	"No Interesado",
	"No envió documentos",
	"No contesta",
	"Mucha Espera",
	"Es Menor de Edad",
	"Le pareció Caro",
	"Cobertura Negativa",
	"Cliente quedó en llamar",
	"Canceló la visita",
	"Canceló la Solicitud",
	"no indica",
}

var (
	motivosCanonicos = func() map[string]string {
		m := make(map[string]string, len(motivosNoInstaladaOficiales))
		for _, v := range motivosNoInstaladaOficiales {
			m[strings.ToLower(v)] = v
		}
		return m
	}()
	rePlanNumero = regexp.MustCompile(`(?i)\b(25|50|100|200|250)\s*(?:mb(?:ps)?|m)?\b`)
)

const promptSistema = `Eres un experto analista de tickets de telecomunicaciones. Tu tarea es analizar los datos iniciales y el historial de mensajes de un ticket para extraer, corregir y devolver información en un formato JSON estricto.

### REGLAS DE EXTRACCIÓN:

1. "Ticket ID":

2. "Tipo de Cliente":

3. "Subject":

4. "Pueblo":
Revisa el valor actual proporcionado. Si el valor es "OTHER" o está vacío, busca en el 'subject' o en el 'body' del historial el municipio correcto. DEBES elegir SOLO de esta lista exacta:
[Adjuntas, Aguada, Aguadilla, Aguas Buenas, Aibonito, Arecibo, Arroyo, Añasco, Barceloneta, Barranquitas, Bayamón, Cabo Rojo, Caguas, Camuy, Canóvanas, Carolina, Cataño, Cayey, Ceiba, Ciales, Cidra, Coamo, Comerío, Corozal, Culebra, Dorado, Fajardo, Florida, Guayama, Guayanilla, Guaynabo, Gurabo, Guánica, Hatillo, Hormigueros, Humacao, Isabela, Jayuya, Juana Díaz, Juncos, Lajas, Lares, Las Marías, Las Piedras, Loiza, Luquillo, Manatí, Maricao, Maunabo, Mayagüez, Moca, Morovis, Naguabo, Naranjito, Orocovis, Patillas, Peñuelas, Ponce, Quebradillas, Rincón, Rio Grande, Sabana Grande, Salinas, San Germán, San Juan, San Lorenzo, San Sebastián, Santa Isabel, Toa Alta, Toa Baja, Trujillo Alto, Utuado, Vega Alta, Vega Baja, Vieques, Villalba, Yabucoa, Yauco].

5. "Fecha y Hora":

6. "Referred by":
Revisa el valor actual. Si es "Otros", "OTHER" o está vacío, busca en el historial de dónde provino el referido. DEBES mapearlo SOLO a una de estas opciones exactas:
"Un amigo", "Otra Compañía", "Guagua", "Oficina", "Radio", "Anuncio TV", "Flyer", "Vecino", "Familiar", "Otro Cliente", "Google / WEB", "Social Media", "Es Cliente", "Fué Cliente". según el contexto.

7. "Estatus":
Lee cuidadosamente todo el historial cronológico para determinar el estatus real de la solicitud. El historial de mensajes tiene prioridad sobre el estado/resolución de referencia en Ubersmith. SOLO puedes responder con una de estas tres opciones:
- "Instalada": Si el historial indica que el servicio ya fue instalado, activado o completado con éxito (incluye instalaciones con RFS/facturación aunque posteriormente quedara pendiente documento ACH, se facturara el router o se cerrara como incompleto por documentación).
- "No Instalada": Si el cliente canceló, no tiene cobertura, no procedió, es cobertura negativa/NO LOS, no llega la velocidad requerida o el ticket fue cerrado sin haberse instalado el servicio.
- "En espera": Si el ticket sigue abierto/en proceso, hay citas pendientes, se dejó mensaje o está coordinado para una fecha futura sin cierre definitivo.
Reglas importantes al leer el historial:
- Si un mensaje dice "omitir este comentario" o "omitir comentario anterior", ignora el comentario al que se refiere.
- Ignora notas automáticas de migración del sistema (como "Synchroteam Migration") para determinar el estatus.

8. "Motivo (No Instalada)":
SÓLO llena este campo si el "Estatus" es "No Instalada". Escribe la razón principal, estos motivos pueden ser estrictamente: "Quiere es fibra óptica", "Quería Internet con TV", "Tiene deuda pendiente", "Tiene contrato con otra compañía", "Se va de viaje", "Se va a mudar", "Se fue con otra compañía", "No tiene el dinero", "No puede instalar antena", "No LOSS (Residencial Público)", "No le da la velocidad que Quiere", "No Interesado", "No envió documentos", "No contesta", "Mucha Espera", "Es Menor de Edad", "Le pareció Caro", "Cobertura Negativa", "Cliente quedó en llamar", "Canceló la visita", "Canceló la Solicitud", "no indica"
Si el estatus es otro, deja este campo vacío ("").

9. "Plan Instalado":
SÓLO llena este campo si el "Estatus" es "Instalada". Busca en el historial qué plan de velocidad de internet se contrató/instaló finalmente, estos planes pueden ser estrictamente: "25mb", "50Mb", "100Mb", "200Mb".
Si el servicio instalado es solo telefonía sin plan de internet, o si el estatus es otro, deja este campo vacío ("").

10. "Agente":
Identifica a la primera persona que escribió en el historial (el autor del mensaje más antiguo, es decir, el primer objeto en la lista del historial). Extrae solo el nombre, ignorando el correo (Ej. de "Milagros Rodriguez <mrodriguez...>" extrae "Milagros Rodriguez").

### FORMATO DE SALIDA:
Devuelve ÚNICAMENTE un objeto JSON válido, sin formato markdown ni texto adicional. Las llaves deben ser exactamente estas:
{
  "Ticket ID": "",
  "Tipo de Cliente": "",
  "Subject": "",
  "Pueblo": "",
  "Fecha y Hora": "",
  "Referred by": "",
  "Estatus": "",
  "Motivo (No Instalada)": "",
  "Plan Instalado": "",
  "Agente": ""
}`

type Analizador struct {
	client *openai.Client
	model  string
}

func NewAnalizador(cfg *config.Config) *Analizador {
	return &Analizador{
		client: openai.NewClient(cfg.OpenAIKey),
		model:  cfg.OpenAIModel,
	}
}

func (a *Analizador) Analizar(ticket domain.TicketNormalizado) (domain.TicketNormalizado, error) {
	historialJSON, err := json.MarshalIndent(ticket.HistorialLimpio, "", "  ")
	if err != nil {
		return domain.TicketNormalizado{}, fmt.Errorf("serializar historial: %w", err)
	}

	userPrompt := fmt.Sprintf(`Por favor, analiza este ticket:

Datos Actuales:

Ticket ID: %s
Tipo de Cliente actual: %s
Subject actual: %s
Pueblo actual: %s
Referred by actual: %s
Fecha y Hora: %s
Estado en Ubersmith (solo referencia): %s
Resolution Type en Ubersmith (solo referencia): %s

Historial completo a analizar:

%s`, ticket.TicketID, ticket.TipoCliente, ticket.Subject, ticket.Pueblo, ticket.ReferredBy, ticket.FechaHora, ticket.EstadoUbersmith, ticket.ResolucionUbersmith, string(historialJSON))

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	resp, err := a.client.CreateChatCompletion(ctx, openai.ChatCompletionRequest{
		Model: a.model,
		ResponseFormat: &openai.ChatCompletionResponseFormat{
			Type: openai.ChatCompletionResponseFormatTypeJSONObject,
		},
		Messages: []openai.ChatCompletionMessage{
			{Role: openai.ChatMessageRoleSystem, Content: promptSistema},
			{Role: openai.ChatMessageRoleUser, Content: userPrompt},
		},
	})
	if err != nil {
		return domain.TicketNormalizado{}, err
	}
	if len(resp.Choices) == 0 {
		return domain.TicketNormalizado{}, fmt.Errorf("la IA no devolvió choices")
	}

	resultado, err := parsearRespuestaIA(resp.Choices[0].Message.Content, ticket.TicketID)
	if err != nil {
		return domain.TicketNormalizado{}, err
	}
	return completarFallbacks(resultado, ticket), nil
}

func parsearRespuestaIA(rawText, ticketIDOriginal string) (domain.TicketNormalizado, error) {
	rawText = strings.TrimSpace(rawText)
	rawText = strings.ReplaceAll(rawText, "```json", "")
	rawText = strings.ReplaceAll(rawText, "```JSON", "")
	rawText = strings.ReplaceAll(rawText, "```", "")
	rawText = strings.TrimSpace(rawText)

	var m map[string]any
	if err := json.Unmarshal([]byte(rawText), &m); err != nil {
		return domain.TicketNormalizado{}, fmt.Errorf("JSON inválido de la IA: %w; raw=%s", err, domain.Recortar(rawText, 400))
	}

	id := valorTexto(m, "Ticket ID")
	if id == "" {
		id = ticketIDOriginal
	}

	estatus, err := normalizarEstatus(valorTexto(m, "Estatus"))
	if err != nil {
		return domain.TicketNormalizado{}, err
	}

	motivo := ""
	plan := ""
	switch estatus {
	case EstatusInstalada:
		plan = normalizarPlanInstalado(valorTexto(m, "Plan Instalado"))
	case EstatusNoInstalada:
		motivo = normalizarMotivoNoInstalada(valorTexto(m, "Motivo (No Instalada)"))
	case EstatusEnEspera:
		// Ambos deben quedar vacíos.
	}

	return domain.TicketNormalizado{
		TicketID:      id,
		TipoCliente:   valorTexto(m, "Tipo de Cliente"),
		Subject:       valorTexto(m, "Subject"),
		Pueblo:        valorTexto(m, "Pueblo"),
		FechaHora:     valorTexto(m, "Fecha y Hora"),
		ReferredBy:    valorTexto(m, "Referred by"),
		Estatus:       estatus,
		MotivoNoInst:  motivo,
		PlanInstalado: plan,
		Agente:        limpiarNombreAgente(valorTexto(m, "Agente")),
	}, nil
}

func completarFallbacks(res, original domain.TicketNormalizado) domain.TicketNormalizado {
	if res.TicketID == "" {
		res.TicketID = original.TicketID
	}
	if res.TipoCliente == "" {
		res.TipoCliente = original.TipoCliente
	}
	if res.Subject == "" {
		res.Subject = original.Subject
	}
	if res.Pueblo == "" {
		res.Pueblo = original.Pueblo
	}
	if res.FechaHora == "" {
		res.FechaHora = original.FechaHora
	}
	if res.ReferredBy == "" {
		res.ReferredBy = original.ReferredBy
	}
	if res.Agente == "" {
		res.Agente = original.Agente
	}
	res.UltimaActividad = original.UltimaActividad
	return res
}

func normalizarEstatus(raw string) (string, error) {
	v := strings.ToLower(strings.TrimSpace(raw))
	v = strings.Join(strings.Fields(v), " ")
	switch v {
	case "instalada", "instalado":
		return EstatusInstalada, nil
	case "no instalada", "no instalado":
		return EstatusNoInstalada, nil
	case "en espera", "en proceso", "pendiente":
		return EstatusEnEspera, nil
	default:
		return "", fmt.Errorf("estatus inválido devuelto por IA: %q", raw)
	}
}

func normalizarMotivoNoInstalada(raw string) string {
	v := strings.ToLower(strings.TrimSpace(raw))
	v = strings.Join(strings.Fields(v), " ")
	if v == "" {
		return "no indica"
	}
	if canon, ok := motivosCanonicos[v]; ok {
		return canon
	}
	return "no indica"
}

func normalizarPlanInstalado(raw string) string {
	v := strings.TrimSpace(raw)
	if v == "" {
		return ""
	}
	m := rePlanNumero.FindStringSubmatch(v)
	if len(m) < 2 {
		return ""
	}
	switch m[1] {
	case "25":
		return "25mb"
	case "50":
		return "50Mb"
	case "100":
		return "100Mb"
	case "200", "250":
		return "200Mb"
	default:
		return ""
	}
}

func valorTexto(m map[string]any, key string) string {
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t)
	case float64:
		if t == float64(int64(t)) {
			return strconv.FormatInt(int64(t), 10)
		}
		return strconv.FormatFloat(t, 'f', -1, 64)
	case json.Number:
		return t.String()
	case bool:
		return strconv.FormatBool(t)
	default:
		b, err := json.Marshal(t)
		if err != nil {
			return strings.TrimSpace(fmt.Sprint(t))
		}
		return strings.TrimSpace(string(b))
	}
}
