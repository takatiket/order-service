package transaction

import "go-projects/order-service/pkg"

type Repository interface {
	ICreate
	IUpdateStatus
	IUpdatePayment
	IGetByTxID
}

type transaction struct {
	Package pkg.Package
}

func New(pkg pkg.Package) Repository {
	return &transaction{
		Package: pkg,
	}
}
