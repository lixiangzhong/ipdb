package ipdb

// Region is the public IP ownership record returned by lookups.
type Region struct {
	Country string
	Region  string
	City    string
	ISP     string
	ASN     string
}
