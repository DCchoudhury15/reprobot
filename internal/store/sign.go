package store

import (
	"context"

	"github.com/google/uuid"

	"github.com/DCchoudhury15/reprobot/internal/sign"
)

// SignFunc returns payload signed as payloadType: the envelope to store.
type SignFunc func(payloadType string, payload []byte) ([]byte, error)

// signPendingSQL finds results left for signing through the partial index
// results_unsigned_idx, so it does not read the signed ones.
const signPendingSQL = `
	SELECT report_id, payload, fix_payload, bisect_payload FROM results
	WHERE payload IS NOT NULL
	LIMIT $1 FOR UPDATE SKIP LOCKED`

// SignPending signs up to limit results that a worker left for signing
// (Outcome.Payload). Each payload is passed to signFn byte for byte, its
// envelope is stored in place of it and the payload is cleared. Rows that
// another signer holds are skipped. Each signed report is announced like a
// finished job (ListenDone), so requests waiting for it see it signed. It
// returns how many results it signed; when that is limit, more may wait.
func (s *Store) SignPending(ctx context.Context, limit int, signFn SignFunc) (int, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)

	type pending struct {
		id                  uuid.UUID
		result, fix, bisect *string
	}
	rows, err := tx.Query(ctx, signPendingSQL, limit)
	if err != nil {
		return 0, err
	}
	var todo []pending
	for rows.Next() {
		var p pending
		if err := rows.Scan(&p.id, &p.result, &p.fix, &p.bisect); err != nil {
			rows.Close()
			return 0, err
		}
		todo = append(todo, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}

	signed := func(payloadType string, payload *string) ([]byte, error) {
		if payload == nil {
			return nil, nil
		}
		return signFn(payloadType, []byte(*payload))
	}
	for _, p := range todo {
		env, err := signed(sign.PayloadType, p.result)
		if err != nil {
			return 0, err
		}
		fixEnv, err := signed(sign.FixPayloadType, p.fix)
		if err != nil {
			return 0, err
		}
		bisectEnv, err := signed(sign.BisectPayloadType, p.bisect)
		if err != nil {
			return 0, err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE results SET envelope = $2,
				fix_envelope = coalesce($3, fix_envelope),
				bisect_envelope = coalesce($4, bisect_envelope),
				payload = NULL, fix_payload = NULL, bisect_payload = NULL
			WHERE report_id = $1`,
			p.id, envelopeArg(env), envelopeArg(fixEnv), envelopeArg(bisectEnv)); err != nil {
			return 0, err
		}
		if err := notifyDone(ctx, tx, p.id); err != nil {
			return 0, err
		}
	}
	return len(todo), tx.Commit(ctx)
}
