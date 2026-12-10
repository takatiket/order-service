package entity

// Duitku result codes yang dikembalikan lewat callback/transactionStatus.
// "01" dipakai transactionStatus untuk pending; callback Duitku sendiri hanya
// terpanggil untuk status final (sukses/expired).
const (
	DuitkuResultCodeSuccess = "00"
	DuitkuResultCodePending = "01"
	DuitkuResultCodeFailed  = "02"
)

type (
	// DuitkuInquiryRequest adalah payload "Request Transaction" (v2 Inquiry).
	// MerchantCode, CallbackUrl, ReturnUrl & Signature diisi otomatis oleh
	// externals/duitku.External dari config, caller cukup mengisi field order.
	DuitkuInquiryRequest struct {
		MerchantCode     string               `json:"merchantCode"`
		PaymentAmount    int64                `json:"paymentAmount"`
		PaymentMethod    string               `json:"paymentMethod,omitempty"`
		MerchantOrderId  string               `json:"merchantOrderId"`
		ProductDetails   string               `json:"productDetails"`
		AdditionalParam  string               `json:"additionalParam,omitempty"`
		MerchantUserInfo string               `json:"merchantUserInfo,omitempty"`
		CustomerVaName   string               `json:"customerVaName,omitempty"`
		Email            string               `json:"email"`
		PhoneNumber      string               `json:"phoneNumber,omitempty"`
		ItemDetails      []DuitkuItemDetail   `json:"itemDetails"`
		CustomerDetail   DuitkuCustomerDetail `json:"customerDetail"`
		CallbackUrl      string               `json:"callbackUrl"`
		ReturnUrl        string               `json:"returnUrl"`
		Signature        string               `json:"signature"`
		ExpiryPeriod     int                  `json:"expiryPeriod"`
	}

	DuitkuItemDetail struct {
		Name     string `json:"name"`
		Price    int64  `json:"price"`
		Quantity int64  `json:"quantity"`
	}

	DuitkuCustomerDetail struct {
		FirstName   string `json:"firstName"`
		LastName    string `json:"lastName,omitempty"`
		Email       string `json:"email"`
		PhoneNumber string `json:"phoneNumber,omitempty"`
	}

	// DuitkuInquiryResponse adalah response "Request Transaction". PaymentUrl
	// dikirim ke client untuk menyelesaikan pembayaran (hosted checkout kalau
	// PaymentMethod dikosongkan, atau halaman channel spesifik kalau diisi).
	DuitkuInquiryResponse struct {
		MerchantCode  string `json:"merchantCode"`
		Reference     string `json:"reference"`
		PaymentUrl    string `json:"paymentUrl"`
		VaNumber      string `json:"vaNumber"`
		QrString      string `json:"qrString"`
		Amount        string `json:"amount"`
		StatusCode    string `json:"statusCode"`
		StatusMessage string `json:"statusMessage"`
	}

	DuitkuTransactionCheckRequest struct {
		MerchantCode    string `json:"merchantCode"`
		MerchantOrderId string `json:"merchantOrderId"`
		Signature       string `json:"signature"`
	}

	DuitkuTransactionCheckResponse struct {
		MerchantOrderId string `json:"merchantOrderId"`
		Reference       string `json:"reference"`
		Amount          string `json:"amount"`
		Fee             string `json:"fee"`
		StatusCode      string `json:"statusCode"`
		StatusMessage   string `json:"statusMessage"`
	}

	// DuitkuCallbackRequest adalah payload notifikasi callback Duitku
	// (dikirim sebagai application/x-www-form-urlencoded ke order-service).
	DuitkuCallbackRequest struct {
		MerchantCode     string `json:"merchantCode"`
		Amount           string `json:"amount"`
		MerchantOrderId  string `json:"merchantOrderId"`
		ProductDetails   string `json:"productDetails"`
		AdditionalParam  string `json:"additionalParam"`
		MerchantUserInfo string `json:"merchantUserInfo"`
		PaymentCode      string `json:"paymentCode"`
		ResultCode       string `json:"resultCode"`
		MerchantUserId   string `json:"merchantUserId"`
		Reference        string `json:"reference"`
		Signature        string `json:"signature"`

		// RawBody & RawHeader: payload mentah untuk audit log gateway_requests.
		RawBody   string `json:"-"`
		RawHeader string `json:"-"`
	}
)
