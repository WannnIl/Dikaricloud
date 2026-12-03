package audit

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"

	"dikaricloud/backend/internal/pkg/response"
)

type Entry struct {
	ActorUserID *string
	Action      string
	TargetType  string
	TargetID    string
	IPAddress   string
	UserAgent   string
	Metadata    map[string]any
}

type LogRecord struct {
	ID            int64          `json:"id"`
	ActorUserID   *string        `json:"actorUserId"`
	ActorUsername *string        `json:"actorUsername"`
	Action        string         `json:"action"`
	TargetType    string         `json:"targetType"`
	TargetID      string         `json:"targetId"`
	IPAddress     string         `json:"ipAddress"`
	UserAgent     string         `json:"userAgent"`
	Metadata      map[string]any `json:"metadata"`
	CreatedAt     string         `json:"createdAt"`
}

type Filter struct {
	Action   string
	UserID   string
	IP       string
	From     string
	To       string
	Page     int
	PageSize int
}

type Service struct {
	db *sql.DB
}

func NewService(db *sql.DB) *Service {
	return &Service{db: db}
}

func (s *Service) Log(ctx context.Context, e Entry) {
	metaBytes := []byte("{}")
	if len(e.Metadata) > 0 {
		if b, err := json.Marshal(e.Metadata); err == nil {
			metaBytes = b
		}
	}
	ua := e.UserAgent
	if len(ua) > 512 {
		ua = ua[:512]
	}
	_, _ = s.db.ExecContext(
		ctx,
		`INSERT INTO audit_logs (actor_user_id, action, target_type, target_id, ip_address, user_agent, metadata_json, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		e.ActorUserID,
		e.Action,
		e.TargetType,
		e.TargetID,
		e.IPAddress,
		ua,
		string(metaBytes),
		time.Now().UTC().Format(time.RFC3339),
	)
}

// AdminMetadata keeps file names and paths out of the dashboard API, including older audit records.
func AdminMetadata(targetType string, metadata map[string]any) map[string]any {
	switch targetType {
	case "NODE", "SHARE", "USER_SHARE":
		filtered := make(map[string]any)
		for key, value := range metadata {
			switch key {
			case "nodeId", "nodeIds", "ownerId", "shareId", "targetParentId", "targetType",
				"count", "sizeBytes", "mimeType", "restoredCount", "deleteAll", "deletedCount", "freedBytes",
				"permission", "isFamilyWide", "hasPassword", "expiresAt", "isActive":
				filtered[key] = value
			}
		}
		return filtered
	default:
		return metadata
	}
}

func (s *Service) List(ctx context.Context, f Filter) ([]LogRecord, response.PaginationMeta, error) {
	if f.Page < 1 {
		f.Page = 1
	}
	if f.PageSize < 1 || f.PageSize > 200 {
		f.PageSize = 50
	}

	var conds []string
	var args []any

	if strings.TrimSpace(f.Action) != "" {
		conds = append(conds, "a.action = ?")
		args = append(args, strings.TrimSpace(f.Action))
	}
	if strings.TrimSpace(f.UserID) != "" {
		conds = append(conds, "a.actor_user_id = ?")
		args = append(args, strings.TrimSpace(f.UserID))
	}
	if strings.TrimSpace(f.IP) != "" {
		conds = append(conds, "a.ip_address LIKE ?")
		args = append(args, "%"+strings.TrimSpace(f.IP)+"%")
	}
	if strings.TrimSpace(f.From) != "" {
		conds = append(conds, "a.created_at >= ?")
		args = append(args, strings.TrimSpace(f.From))
	}
	if strings.TrimSpace(f.To) != "" {
		conds = append(conds, "a.created_at <= ?")
		args = append(args, strings.TrimSpace(f.To))
	}

	whereSQL := ""
	if len(conds) > 0 {
		whereSQL = "WHERE " + strings.Join(conds, " AND ")
	}

	var total int
	countQuery := "SELECT COUNT(1) FROM audit_logs a " + whereSQL
	if err := s.db.QueryRowContext(ctx, countQuery, args...).Scan(&total); err != nil {
		return nil, response.PaginationMeta{}, err
	}

	offset := (f.Page - 1) * f.PageSize
	queryArgs := append(append([]any{}, args...), f.PageSize, offset)

	rows, err := s.db.QueryContext(ctx, `
		SELECT a.id, a.actor_user_id, u.username, a.action, a.target_type, a.target_id,
		       a.ip_address, a.user_agent, a.metadata_json, a.created_at
		FROM audit_logs a
		LEFT JOIN users u ON u.id = a.actor_user_id
		`+whereSQL+`
		ORDER BY a.id DESC
		LIMIT ? OFFSET ?
	`, queryArgs...)
	if err != nil {
		return nil, response.PaginationMeta{}, err
	}
	defer rows.Close()

	out := make([]LogRecord, 0)
	for rows.Next() {
		var rec LogRecord
		var metaStr string
		if err := rows.Scan(
			&rec.ID,
			&rec.ActorUserID,
			&rec.ActorUsername,
			&rec.Action,
			&rec.TargetType,
			&rec.TargetID,
			&rec.IPAddress,
			&rec.UserAgent,
			&metaStr,
			&rec.CreatedAt,
		); err != nil {
			return nil, response.PaginationMeta{}, err
		}
		rec.Metadata = map[string]any{}
		_ = json.Unmarshal([]byte(metaStr), &rec.Metadata)
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, response.PaginationMeta{}, err
	}

	totalPages := (total + f.PageSize - 1) / f.PageSize
	if totalPages == 0 {
		totalPages = 1
	}
	return out, response.PaginationMeta{
		Page:       f.Page,
		PageSize:   f.PageSize,
		TotalItems: total,
		TotalPages: totalPages,
	}, nil
}
