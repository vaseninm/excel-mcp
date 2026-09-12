// Package schemas embeds the canonical Excel Live MCP protocol schema.
package schemas

import _ "embed"

// DocumentID is the stable identifier of the embedded protocol schema.
const DocumentID = "https://excel-live-mcp.local/schemas/v1/protocol.json"

//go:embed protocol.json
var protocolJSON []byte

// ProtocolJSON returns a copy of the canonical protocol schema.
func ProtocolJSON() []byte {
	return append([]byte(nil), protocolJSON...)
}
