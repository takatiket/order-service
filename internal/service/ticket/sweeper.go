package ticket

import (
	"context"
	"errors"
	"time"

	obEntity "go-projects/order-service/internal/adapter/outbound/entity"
	eventClient "go-projects/order-service/internal/adapter/outbound/externals/event"

	"go.uber.org/zap"
	"gorm.io/gorm"
)

const (
	sweepBatch = 100
	// jeda setelah batas bayar sebelum disapu: memberi callback Duitku
	// kesempatan sampai lebih dulu.
	paymentGrace = time.Minute
	// bila status di Duitku terus tidak bisa dicek selama ini setelah batas
	// bayar, transaksi dibatalkan. Bila ternyata dibayar, callback menandainya
	// REFUND_REQUIRED.
	uncheckableAfter = time.Hour
	// PROCESSING lebih lama dari ini dianggap ditinggal mati pemrosesnya.
	processingStaleAfter = 5 * time.Minute
	reconcileEvery       = 5 * time.Minute
)

// Sweep menjalankan satu putaran pembersihan. Aman dijalankan paralel: slot
// hanya dikembalikan lewat script atomik atau compare-and-set status.
func (s service) Sweep(ctx context.Context) {
	if ok, err := s.Cache.Ticket.TryLock(ctx, "sweeper", s.cfg.SweepInterval*9/10); err != nil || !ok {
		return
	}
	if err := s.sweepReservations(ctx); err != nil {
		s.logger.Error("sweep reservations failed", zap.Error(err))
	}
	if err := s.sweepPayments(ctx); err != nil {
		s.logger.Error("sweep payments failed", zap.Error(err))
	}
	if ok, err := s.Cache.Ticket.TryLock(ctx, "reconcile", reconcileEvery); err == nil && ok {
		if _, err := s.reconcile(ctx); err != nil {
			s.logger.Error("reconcile failed", zap.Error(err))
		}
	}
}

// sweepReservations mengembalikan slot reservasi yang tidak pernah di-claim.
func (s service) sweepReservations(ctx context.Context) error {
	now := s.clock()
	due, err := s.Cache.Ticket.DueReservations(ctx, now, sweepBatch)
	if err != nil {
		return err
	}
	for _, r := range due {
		log := s.logger.With(zap.String("tx_id", r.TxID), zap.Int64("event_id", r.EventID))

		// claim bisa mati setelah commit tapi sebelum membersihkan reservasi:
		// bila transaksinya ada, slot sudah dipegang transaksi itu.
		_, err := s.Repository.Transaction.GetByTxID(ctx, s.repository.DB, r.TxID)
		switch {
		case err == nil:
			if err := s.Cache.Ticket.CompleteReservation(ctx, r); err != nil {
				log.Error("failed to drop claimed reservation", zap.Error(err))
			}
		case errors.Is(err, gorm.ErrRecordNotFound):
			released, err := s.Cache.Ticket.ReleaseReservation(ctx, r, now)
			if err != nil {
				log.Error("failed to release reservation", zap.Error(err))
				continue
			}
			if !released {
				continue
			}
			log.Info("reservation expired", zap.Int64("quantity", r.Quantity))
			// claim yang mati di tengah jalan mungkin sudah memotong kuota final.
			if r.Locked {
				s.releaseQuotaHold(ctx, r.EventID, r.Quantity, r.TxID)
			}
		default:
			log.Error("failed to look up transaction for reservation", zap.Error(err))
		}
	}
	return nil
}

// sweepPayments menyelesaikan transaksi yang callback-nya tidak pernah tuntas.
func (s service) sweepPayments(ctx context.Context) error {
	now := s.clock()

	stuck, err := s.Repository.Transaction.ListStuckProcessing(ctx, s.repository.DB, now.Add(-processingStaleAfter), sweepBatch)
	if err != nil {
		return err
	}
	for _, record := range stuck {
		log := s.logger.With(zap.String("flow", "sweeper"), zap.String("tx_id", record.TxID))
		if err := s.fulfilPaidTransaction(ctx, record, log); err != nil {
			log.Warn("stuck transaction not resolved yet", zap.Error(err))
		}
	}

	expired, err := s.Repository.Transaction.ListExpiredPending(ctx, s.repository.DB, now.Add(-paymentGrace), sweepBatch)
	if err != nil {
		return err
	}
	for _, record := range expired {
		if err := s.resolveExpired(ctx, record, now); err != nil {
			s.logger.Warn("expired transaction not resolved yet", zap.String("tx_id", record.TxID), zap.Error(err))
		}
	}
	return nil
}

func (s service) resolveExpired(ctx context.Context, record obEntity.Transaction, now time.Time) error {
	log := s.logger.With(zap.String("flow", "sweeper"), zap.String("tx_id", record.TxID))

	check, err := s.External.Duitku.TransactionCheck(ctx, obEntity.DuitkuTransactionCheckRequest{
		MerchantOrderId: record.TxID,
	})
	if err != nil {
		if record.ExpiresAt != nil && now.Sub(*record.ExpiresAt) > uncheckableAfter {
			return s.cancelPending(ctx, record, "payment expired, status unavailable at duitku")
		}
		return err
	}

	if check.StatusCode != obEntity.DuitkuResultCodeSuccess {
		return s.cancelPending(ctx, record, "payment expired")
	}
	if !amountMatches(check.Amount, record.Amount) {
		return ErrAmountMismatch
	}
	return s.completePaidTransaction(ctx, record, log)
}

// QuotaDrift: counter Redis tidak sesuai dengan stok final dikurangi slot yang
// sedang ditahan.
type QuotaDrift struct {
	EventID  int64
	Counter  int64
	Expected int64
}

// reconcile hanya melaporkan selisih (invariant §4.6 #3), tidak mengoreksi:
// selisih sesaat wajar selama ada checkout yang sedang berjalan.
func (s service) reconcile(ctx context.Context) ([]QuotaDrift, error) {
	counters, err := s.Cache.Ticket.Counters(ctx)
	if err != nil {
		return nil, err
	}
	reserved, err := s.Cache.Ticket.ReservedQuantities(ctx)
	if err != nil {
		return nil, err
	}
	open, err := s.Repository.Transaction.OpenQuantities(ctx, s.repository.DB)
	if err != nil {
		return nil, err
	}

	var drifts []QuotaDrift
	for eventID, counter := range counters {
		event, err := s.External.Event.GetByID(ctx, eventID)
		if errors.Is(err, eventClient.ErrEventNotFound) {
			continue
		}
		if err != nil {
			return drifts, err
		}
		expected := event.QuotaRemaining - reserved[eventID] - open[eventID]
		if counter != expected {
			s.logger.Warn("ticket quota drift",
				zap.Int64("event_id", eventID),
				zap.Int64("redis_counter", counter),
				zap.Int64("expected", expected),
			)
			drifts = append(drifts, QuotaDrift{EventID: eventID, Counter: counter, Expected: expected})
		}
	}
	return drifts, nil
}

type ISweeper interface {
	Sweep(ctx context.Context)
}
