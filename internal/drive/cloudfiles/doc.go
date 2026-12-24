// Package cloudfiles is the Windows Cloud Files API, the one OneDrive is built on: a
// folder whose files show in Explorer with their names, sizes and dates, while
// their bytes stay elsewhere until something opens them.
//
// It is adapted from filex by BRF Tech (MIT, see NOTICE), whose authors tested it on
// GitHub's Windows machines; "lab" in the comments is their lab. Changes for Burrow:
// large files open before they are here in full (progressive hydration), failures
// carry the reason, a request that isn't aligned is widened, a folder whose listing
// failed is asked for again, and Release keeps only what was never sent.
//
// It only holds the platform: registering a folder with Explorer (WinRT, without
// cgo), connecting to it, turning the platform's callbacks into calls on a Provider,
// and the operations on placeholders. What it all means is up to the Provider.
//
// The implementation is for 64-bit Windows, amd64 and arm64. Everywhere else the same
// functions report ErrUnsupported.
package cloudfiles
