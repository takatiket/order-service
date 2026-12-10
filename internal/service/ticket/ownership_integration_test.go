//go:build integration

package ticket

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	obEntity "go-projects/order-service/internal/adapter/outbound/entity"
	ucEntity "go-projects/order-service/internal/service/entity/ticket"
)

var (
	owner    = ucEntity.Actor{UserID: testAuthorID}
	stranger = ucEntity.Actor{UserID: testAuthorID + 1}
	admin    = ucEntity.Actor{UserID: 1, IsAdmin: true}
)

func ownerRedeem(code string) ucEntity.RedeemRequest {
	return ucEntity.RedeemRequest{TicketCode: code, Actor: owner}
}

// 2.8: hanya pemilik event (atau admin) yang bisa check-in.
func TestRedeem_OnlyEventOwner(t *testing.T) {
	e := newEnv(t)
	eventID := e.createEvent(0, 10)
	code := e.createTicket(eventID, obEntity.UserTicketStatusActive, time.Now().Add(time.Hour))

	for name, actor := range map[string]ucEntity.Actor{"organizer lain": stranger, "tanpa identitas": {}} {
		err := e.svc.Redeem(context.Background(), ucEntity.RedeemRequest{TicketCode: code, Actor: actor})
		if !errors.Is(err, ErrNotEventOwner) {
			t.Fatalf("%s: err = %v, want ErrNotEventOwner", name, err)
		}
	}
	var ticket obEntity.UserTicket
	if err := testDB.Where("code = ?", code).First(&ticket).Error; err != nil {
		t.Fatal(err)
	}
	if ticket.Status != obEntity.UserTicketStatusActive {
		t.Fatalf("tiket berubah menjadi %s oleh pemanggil yang ditolak", ticket.Status)
	}

	if err := e.svc.Redeem(context.Background(), ucEntity.RedeemRequest{TicketCode: code, Actor: admin}); err != nil {
		t.Fatalf("admin: %v", err)
	}
}

// 2.6: daftar peserta hanya untuk pemilik event.
func TestListEventTickets_OnlyEventOwner(t *testing.T) {
	e := newEnv(t)
	eventID := e.createEvent(0, 10)
	e.createTicket(eventID, obEntity.UserTicketStatusActive, time.Now().Add(time.Hour))

	if _, err := e.svc.ListEventTickets(context.Background(), eventID, stranger); !errors.Is(err, ErrNotEventOwner) {
		t.Fatalf("organizer lain: err = %v", err)
	}
	if _, err := e.svc.ListEventTickets(context.Background(), eventID+999999, owner); !errors.Is(err, ErrEventNotFound) {
		t.Fatalf("event tak dikenal: err = %v", err)
	}
	for name, actor := range map[string]ucEntity.Actor{"pemilik": owner, "admin": admin} {
		got, err := e.svc.ListEventTickets(context.Background(), eventID, actor)
		if err != nil || got.Total != 1 {
			t.Fatalf("%s: total = %d err = %v", name, got.Total, err)
		}
	}
}

// 2.7: transaksi mencatat pemilik event, bukan hardcode.
func TestPurchase_RecordsEventAuthor(t *testing.T) {
	e := newEnv(t)
	eventID := e.createEvent(0, 10)

	reservation, err := e.svc.InitOrder(e.ctx(), ucEntity.InitOrderRequest{EventID: eventID, Quantity: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Purchase(e.ctx(), ucEntity.PurchaseRequest{TxID: reservation.TxID}); err != nil {
		t.Fatal(err)
	}

	want := sql.NullInt64{Int64: testAuthorID, Valid: true}
	if got := e.transaction(reservation.TxID).AuthorID; got != want {
		t.Fatalf("author_id = %+v, want %+v", got, want)
	}
}
