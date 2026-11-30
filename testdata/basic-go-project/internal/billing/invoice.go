package billing

// Invoice is a customer invoice.
type Invoice struct {
	Number string
	Cents  int64
}

// Total returns the invoice total in cents.
func (i Invoice) Total() int64 { return i.Cents }

// FormatInvoiceNumber pads an invoice number.
func FormatInvoiceNumber(n int) string { return "INV-" + string(rune('0'+n%10)) }
