//go:build integration

package ticket

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	obEntity "go-projects/order-service/internal/adapter/outbound/entity"
	ticketRepo "go-projects/order-service/internal/adapter/outbound/repository/userTicket"
)

func (e *env) createTicket(eventID int64, status string, validUntil time.Time) string {
	e.t.Helper()
	code := uuid.NewString()
	err := testDB.Create(&obEntity.UserTicket{
		UserID:     e.userID,
		EventID:    eventID,
		Code:       code,
		Status:     status,
		ValidUntil: validUntil,
	}).Error
	if err != nil {
		e.t.Fatal(err)
	}
	return code
}

// 1.8: redeem paralel -> tepat satu sukses.
func TestRedeem_ParallelOnlyOneSucceeds(t *testing.T) {
	e := newEnv(t)
	eventID := e.createEvent(0, 10)
	code := e.createTicket(eventID, obEntity.UserTicketStatusActive, time.Now().Add(24*time.Hour))

	const callers = 10
	var (
		wg        sync.WaitGroup
		mu        sync.Mutex
		succeeded int
	)
	start := make(chan struct{})
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			err := e.svc.Redeem(context.Background(), ownerRedeem(code))
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				succeeded++
			case errors.Is(err, ticketRepo.ErrTicketAlreadyRedeemed):
			default:
				t.Errorf("unexpected redeem error: %v", err)
			}
		}()
	}
	close(start)
	wg.Wait()

	if succeeded != 1 {
		t.Fatalf("successful redeems = %d, want 1", succeeded)
	}

	var ticket obEntity.UserTicket
	if err := testDB.Where("code = ?", code).First(&ticket).Error; err != nil {
		t.Fatal(err)
	}
	if ticket.Status != obEntity.UserTicketStatusRedeemed || ticket.RedeemedAt == nil {
		t.Fatalf("ticket = %s / redeemed_at %v, want REDEEMED with timestamp", ticket.Status, ticket.RedeemedAt)
	}
}

func TestRedeem_Rejections(t *testing.T) {
	e := newEnv(t)
	eventID := e.createEvent(0, 10)

	cases := []struct {
		name string
		code string
		want error
	}{
		{"unknown code", uuid.NewString(), ticketRepo.ErrTicketNotFound},
		{"expired", e.createTicket(eventID, obEntity.UserTicketStatusActive, time.Now().Add(-time.Hour)), ticketRepo.ErrTicketExpired},
		{"cancelled", e.createTicket(eventID, obEntity.UserTicketStatusCancelled, time.Now().Add(time.Hour)), ticketRepo.ErrTicketNotActive},
		{"empty code", "  ", ErrTicketCodeRequired},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := e.svc.Redeem(context.Background(), ownerRedeem(tc.code))
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
}
