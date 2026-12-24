// Package product names the consumer edition: the app with accounts, the drive and the
// Connect server. The self-hosted server, its command and its image are Burrow whatever
// is written here. docs/PRODUCT.md, "Changing the name", lists what else goes with it.
package product

const (
	Name    = "Netspline"
	ID      = "netspline" // the same for file names and links: lowercase letters only
	Connect = Name + " Connect"
	Links   = ID + "://" // links that open the app
)
