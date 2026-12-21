package worker

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/DCchoudhury15/reprobot/internal/sign"
	"github.com/DCchoudhury15/reprobot/internal/store"
)

// SignQueue is the part of the store a Signer uses. *store.Store is one.
type SignQueue interface {
	SignPending(ctx context.Context, limit int, signFn store.SignFunc) (int, error)
	ListenDone(ctx context.Context, listening func(), done func(reportID uuid.UUID)) error
}

// signBatch is how many results one SignPending call signs at most.
const signBatch = 100

// Signer signs the results that workers left for it (Worker.SignLater). It
// runs as its own process (reprobot signer) on a machine that runs no
// reports, so code that breaks out of a sandbox cannot take the key. It
// wakes when a job finishes (Store.ListenDone) and also looks every
// PollInterval, for the times it was not listening.
type Signer struct {
	Store        SignQueue
	Key          ed25519.PrivateKey
	PollInterval time.Duration // default DefaultPollInterval

	wake wakeup
}

// Serve signs results until ctx is cancelled.
func (s *Signer) Serve(ctx context.Context) error {
	if s.Store == nil || s.Key == nil {
		return errors.New("signer: Store and Key must be set")
	}
	poll := s.PollInterval
	if poll <= 0 {
		poll = DefaultPollInterval
	}
	var wg sync.WaitGroup
	wg.Go(func() { s.listen(ctx) })
	for ctx.Err() == nil {
		woken := s.wake.wait()
		n, err := s.Store.SignPending(ctx, signBatch, s.sign)
		if err != nil {
			if ctx.Err() == nil {
				slog.Error("sign results", "err", err)
			}
			sleep(ctx, poll)
			continue
		}
		if n > 0 {
			slog.Info("signed results", "count", n)
		}
		if n < signBatch {
			idle(ctx, poll, woken)
		}
	}
	wg.Wait()
	return nil
}

// sign is the store.SignFunc of the Signer.
func (s *Signer) sign(payloadType string, payload []byte) ([]byte, error) {
	return json.Marshal(sign.SignAs(s.Key, payloadType, payload))
}

// listen wakes Serve whenever a job finishes, until ctx ends. It also wakes
// it once listening starts, for results stored before that.
func (s *Signer) listen(ctx context.Context) {
	for {
		err := s.Store.ListenDone(ctx, s.wake.wake, func(uuid.UUID) { s.wake.wake() })
		if ctx.Err() != nil {
			return
		}
		slog.Warn("listen for finished jobs; signing on the poll only until it works again", "err", err, "retry", listenRetry)
		sleep(ctx, listenRetry)
	}
}
