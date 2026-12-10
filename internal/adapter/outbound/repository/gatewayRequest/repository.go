package gatewayRequest

import "go-projects/order-service/pkg"

type Repository interface {
	ICreate
}

type gatewayRequest struct {
	Package pkg.Package
}

func New(pkg pkg.Package) Repository {
	return &gatewayRequest{
		Package: pkg,
	}
}
