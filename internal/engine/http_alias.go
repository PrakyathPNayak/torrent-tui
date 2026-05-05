package engine

import "net/http"

// stdHTTPRequest aliases net/http.Request so engine.go can take a typed
// parameter without importing net/http directly in its signature block.
// Kept in a separate file purely to keep engine.go focused.
type stdHTTPRequest = http.Request
