package domain

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func (s *PostgresStore) ListMediaFlows(ctx context.Context) ([]MediaFlowRecord, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, name, description, kind, enabled, locked, graph_json, sort_order, last_run_at, created_at, updated_at
		FROM core.media_flows
		ORDER BY sort_order ASC, created_at ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []MediaFlowRecord
	for rows.Next() {
		var rec MediaFlowRecord
		var rawGraph []byte
		if err := rows.Scan(
			&rec.ID, &rec.Name, &rec.Description, &rec.Kind,
			&rec.Enabled, &rec.Locked, &rawGraph, &rec.SortOrder,
			&rec.LastRunAt, &rec.CreatedAt, &rec.UpdatedAt,
		); err != nil {
			return nil, err
		}
		if len(rawGraph) > 0 {
			_ = json.Unmarshal(rawGraph, &rec.Graph)
		}
		if rec.Graph.Version == 0 {
			rec.Graph.Version = 1
		}
		if rec.Graph.Nodes == nil {
			rec.Graph.Nodes = []MediaFlowNode{}
		}
		if rec.Graph.Edges == nil {
			rec.Graph.Edges = []MediaFlowEdge{}
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

func (s *PostgresStore) GetMediaFlow(ctx context.Context, id string) (*MediaFlowRecord, error) {
	var rec MediaFlowRecord
	var rawGraph []byte
	err := s.pool.QueryRow(ctx, `
		SELECT id, name, description, kind, enabled, locked, graph_json, sort_order, last_run_at, created_at, updated_at
		FROM core.media_flows
		WHERE id = $1
	`, id).Scan(
		&rec.ID, &rec.Name, &rec.Description, &rec.Kind,
		&rec.Enabled, &rec.Locked, &rawGraph, &rec.SortOrder,
		&rec.LastRunAt, &rec.CreatedAt, &rec.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if len(rawGraph) > 0 {
		_ = json.Unmarshal(rawGraph, &rec.Graph)
	}
	if rec.Graph.Version == 0 {
		rec.Graph.Version = 1
	}
	if rec.Graph.Nodes == nil {
		rec.Graph.Nodes = []MediaFlowNode{}
	}
	if rec.Graph.Edges == nil {
		rec.Graph.Edges = []MediaFlowEdge{}
	}
	return &rec, nil
}

func (s *PostgresStore) UpsertMediaFlow(ctx context.Context, f *MediaFlowRecord) error {
	if strings.TrimSpace(f.ID) == "" {
		f.ID = "flow_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	}
	if f.Kind == "" {
		f.Kind = MediaFlowKindCustom
	}
	if f.Graph.Version == 0 {
		f.Graph.Version = 1
	}
	if f.Graph.Nodes == nil {
		f.Graph.Nodes = []MediaFlowNode{}
	}
	if f.Graph.Edges == nil {
		f.Graph.Edges = []MediaFlowEdge{}
	}
	rawGraph, err := json.Marshal(f.Graph)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	if f.CreatedAt.IsZero() {
		f.CreatedAt = now
	}
	f.UpdatedAt = now
	_, err = s.pool.Exec(ctx, `
		INSERT INTO core.media_flows
			(id, name, description, kind, enabled, locked, graph_json, sort_order, last_run_at, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		ON CONFLICT (id) DO UPDATE SET
			name        = EXCLUDED.name,
			description = EXCLUDED.description,
			kind        = EXCLUDED.kind,
			enabled     = EXCLUDED.enabled,
			locked      = EXCLUDED.locked,
			graph_json  = EXCLUDED.graph_json,
			sort_order  = EXCLUDED.sort_order,
			last_run_at = COALESCE(EXCLUDED.last_run_at, core.media_flows.last_run_at),
			updated_at  = EXCLUDED.updated_at
	`, f.ID, f.Name, f.Description, f.Kind, f.Enabled, f.Locked, rawGraph, f.SortOrder, f.LastRunAt, f.CreatedAt, f.UpdatedAt)
	return err
}

func (s *PostgresStore) DeleteMediaFlow(ctx context.Context, id string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM core.media_flows WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *PostgresStore) RecordMediaFlowRun(ctx context.Context, run *MediaFlowRunRecord) error {
	if run.Details == nil {
		run.Details = map[string]any{}
	}
	raw, _ := json.Marshal(run.Details)
	if run.Status == "" {
		run.Status = "ok"
	}
	err := s.pool.QueryRow(ctx, `
		INSERT INTO core.media_flow_runs (flow_id, status, summary, details_json)
		VALUES ($1, $2, $3, $4)
		RETURNING id::text, created_at
	`, run.FlowID, run.Status, run.Summary, raw).Scan(&run.ID, &run.CreatedAt)
	if err != nil {
		return err
	}
	_, _ = s.pool.Exec(ctx, `UPDATE core.media_flows SET last_run_at = $2 WHERE id = $1`, run.FlowID, run.CreatedAt)
	return nil
}

func (s *PostgresStore) ListMediaFlowRuns(ctx context.Context, flowID string, limit int) ([]MediaFlowRunRecord, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, flow_id, status, summary, details_json, created_at
		FROM core.media_flow_runs
		WHERE flow_id = $1
		ORDER BY created_at DESC
		LIMIT $2
	`, flowID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []MediaFlowRunRecord
	for rows.Next() {
		var rec MediaFlowRunRecord
		var raw []byte
		if err := rows.Scan(&rec.ID, &rec.FlowID, &rec.Status, &rec.Summary, &raw, &rec.CreatedAt); err != nil {
			return nil, err
		}
		if len(raw) > 0 {
			_ = json.Unmarshal(raw, &rec.Details)
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}
