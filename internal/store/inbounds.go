package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/k9032431-cmd/cloudrix/internal/model"
)

const inboundCols = `id, tag, protocol, listen, port, address, remark, COALESCE(core_id, 0), node_id, enabled, settings`

func scanInbound(row interface{ Scan(...any) error }) (*model.Inbound, error) {
	var in model.Inbound
	var node sql.NullInt64
	var settings string
	err := row.Scan(&in.ID, &in.Tag, &in.Protocol, &in.Listen, &in.Port, &in.Address, &in.Remark, &in.CoreID, &node, &in.Enabled, &settings)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if node.Valid {
		in.NodeID = &node.Int64
	}
	if err := json.Unmarshal([]byte(settings), &in.Settings); err != nil {
		return nil, err
	}
	return &in, nil
}

func nullID(id *int64) sql.NullInt64 {
	if id == nil {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: *id, Valid: true}
}

// CreateInbound stores a new inbound with its first host, made of the
// inbound's address, remark, SNI and fingerprint.
func (s *Store) CreateInbound(ctx context.Context, in *model.Inbound) error {
	settings, _ := json.Marshal(in.Settings)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx,
		`INSERT INTO inbounds (tag, protocol, listen, port, address, remark, core_id, node_id, enabled, settings) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		in.Tag, in.Protocol, in.Listen, in.Port, in.Address, in.Remark, in.CoreID, nullID(in.NodeID), in.Enabled, string(settings))
	if isUnique(err) {
		return ErrConflict
	}
	if isForeignKey(err) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if in.ID, err = res.LastInsertId(); err != nil {
		return err
	}
	h := model.Host{InboundID: in.ID, Enabled: true, HostSettings: model.HostSettings{
		Remark: in.Remark, Address: nonEmpty(in.Address), SNI: nonEmpty(in.Settings.SNI), Fingerprint: in.Settings.Fingerprint,
	}}
	if err := insertHost(ctx, tx, &h); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	in.Hosts = []model.Host{h}
	return nil
}

func (s *Store) UpdateInbound(ctx context.Context, in *model.Inbound) error {
	return updateInbound(ctx, s.db, in)
}

// MoveInbounds saves inbounds together with their hosts, all or none.
func (s *Store) MoveInbounds(ctx context.Context, inbounds []*model.Inbound) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		for _, in := range inbounds {
			if err := updateInbound(ctx, tx, in); err != nil {
				return err
			}
			for i := range in.Hosts {
				if err := updateHost(ctx, tx, &in.Hosts[i]); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func updateInbound(ctx context.Context, db execer, in *model.Inbound) error {
	settings, _ := json.Marshal(in.Settings)
	res, err := db.ExecContext(ctx,
		`UPDATE inbounds SET tag = ?, protocol = ?, listen = ?, port = ?, address = ?, remark = ?, core_id = ?, node_id = ?, enabled = ?, settings = ? WHERE id = ?`,
		in.Tag, in.Protocol, in.Listen, in.Port, in.Address, in.Remark, in.CoreID, nullID(in.NodeID), in.Enabled, string(settings), in.ID)
	if isUnique(err) {
		return ErrConflict
	}
	if isForeignKey(err) {
		return ErrNotFound
	}
	return affected(res, err)
}

func (s *Store) DeleteInbound(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM inbounds WHERE id = ?`, id)
	return affected(res, err)
}

func (s *Store) GetInbound(ctx context.Context, id int64) (*model.Inbound, error) {
	in, err := scanInbound(s.db.QueryRowContext(ctx, `SELECT `+inboundCols+` FROM inbounds WHERE id = ?`, id))
	if err != nil {
		return nil, err
	}
	return in, s.attachHosts(ctx, []*model.Inbound{in})
}

func (s *Store) ListInbounds(ctx context.Context) ([]*model.Inbound, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+inboundCols+` FROM inbounds ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*model.Inbound{}
	for rows.Next() {
		in, err := scanInbound(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, in)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	return out, s.attachHosts(ctx, out)
}

// nonEmpty makes a one-item list of v, or an empty one.
func nonEmpty(v string) []string {
	if v == "" {
		return []string{}
	}
	return []string{v}
}
