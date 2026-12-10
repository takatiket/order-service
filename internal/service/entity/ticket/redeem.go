package ticket

type (
	RedeemRequest struct {
		TicketCode string `json:"ticket_code"`
		Actor      Actor  `json:"-"`
	}
)
