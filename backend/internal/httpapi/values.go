package httpapi

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"time"
)

var uuidPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
var instantPattern = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\.[0-9]{1,9})?(?:Z|[+-](?:[01][0-9]|2[0-3]):[0-5][0-9])$`)

func ValidID(value string) bool { return uuidPattern.MatchString(value) }

// NewID gera um UUID versão 7 (RFC 9562): 48 bits de milissegundos seguidos de
// bits aleatórios. Ordenar por id equivale a ordenar pela criação, então listas
// paginadas por id saem em ordem previsível em vez de embaralhadas.
func NewID() string {
	var value [16]byte
	if _, err := rand.Read(value[6:]); err != nil {
		panic(fmt.Errorf("generate ID: %w", err))
	}
	milliseconds := uint64(time.Now().UnixMilli())
	for i := 5; i >= 0; i-- {
		value[i] = byte(milliseconds)
		milliseconds >>= 8
	}
	value[6] = value[6]&0x0f | 0x70
	value[8] = value[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", value[:4], value[4:6], value[6:8], value[8:10], value[10:])
}

type Page struct {
	Limit   int
	AfterID string
}

type PageResult[T any] struct {
	Items      []T    `json:"items"`
	NextCursor string `json:"next_cursor,omitempty"`
}

func ParsePage(query url.Values) (Page, error) {
	page := Page{Limit: 25}
	if values, exists := query["limit"]; exists {
		if len(values) != 1 {
			return Page{}, fmt.Errorf("limit must occur once")
		}
		limit, err := strconv.Atoi(values[0])
		if err != nil || limit < 1 || limit > 100 {
			return Page{}, fmt.Errorf("limit must be between 1 and 100")
		}
		page.Limit = limit
	}
	if values, exists := query["cursor"]; exists {
		if len(values) != 1 {
			return Page{}, fmt.Errorf("cursor must occur once")
		}
		id, err := base64.RawURLEncoding.DecodeString(values[0])
		if err != nil || !ValidID(string(id)) {
			return Page{}, fmt.Errorf("invalid cursor")
		}
		page.AfterID = string(id)
	}
	return page, nil
}

func Cursor(id string) string { return base64.RawURLEncoding.EncodeToString([]byte(id)) }

func ParseInstant(value string) (time.Time, error) {
	if !instantPattern.MatchString(value) {
		return time.Time{}, fmt.Errorf("instant must include an RFC3339 offset")
	}
	instant, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return time.Time{}, fmt.Errorf("instant must include an RFC3339 offset")
	}
	return instant.UTC(), nil
}
