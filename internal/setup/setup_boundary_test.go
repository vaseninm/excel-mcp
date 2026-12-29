package setup

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"
)

func TestSetupReadRequestStrictVersionedBoundedAndNotAnExecutor(t *testing.T) {
	valid := `{"version":1,"discovery":{"clients":["codex"],"codex":{"override_home":"/Users/test/profile","confirmed_config_file":"/Users/test/profile/config.toml"}}}`
	if _, err := ReadSetupReadRequest(strings.NewReader(valid)); err != nil {
		t.Fatal(err)
	}
	for _, input := range []string{
		`{"version":2,"discovery":{"clients":[]}}`,
		`{"version":1,"Version":1,"discovery":{"clients":[]}}`,
		`{"version":1,"version":1,"discovery":{"clients":[]}}`,
		`{"version":1,"discovery":{"clients":["codex","codex"]}}`,
		`{"version":1,"discovery":{"clients":["unknown"]}}`,
		`{"version":1,"discovery":{"clients":[],"argv":["DO-NOT-ECHO"]}}`,
		`{"version":1,"discovery":{"clients":[]},"plan":{"command":"DO-NOT-ECHO"}}`,
		`{"version":1,"discovery":{"clients":[]},"approved":true}`,
		`{"version":1,"discovery":{"clients":[],"codex":{"override_home":"../DO-NOT-ECHO"}}}`,
		`{"version":1,"discovery":{"clients":[]}} {}`,
		strings.Repeat(" ", MaxDocumentBytes+1),
		string([]byte{0xff}),
	} {
		if _, err := ReadSetupReadRequest(strings.NewReader(input)); err == nil || strings.Contains(err.Error(), "DO-NOT-ECHO") {
			t.Fatal("unsafe request accepted or echoed", err)
		}
	}
	if _, err := ReadSetupReadRequest(nil); err == nil {
		t.Fatal("missing input accepted")
	}
	for _, action := range []string{"apply", "repair", "pair", "uninstall", "exec"} {
		if _, err := RunSetupRead(context.Background(), action, DiscoveryEnvironment{}, SetupReadRequest{Version: 1}, nil); err == nil {
			t.Fatal("mutating/unselected action accepted", action)
		}
	}
}

type setupShortWriter struct{}

func (setupShortWriter) Write(data []byte) (int, error) { return len(data) - 1, nil }

func TestSetupReadResponseRejectsInvalidContractsAndShortOutput(t *testing.T) {
	response := SetupReadResponse{Version: ModelVersion, Action: "plan", ErrorCode: "PLAN_REVIEW_REQUIRED"}
	var buffer bytes.Buffer
	if err := WriteSetupReadResponse(&buffer, response); err != nil || !bytes.HasSuffix(buffer.Bytes(), []byte("\n")) {
		t.Fatal(err)
	}
	if err := WriteSetupReadResponse(setupShortWriter{}, response); err != io.ErrShortWrite {
		t.Fatal("short response ignored", err)
	}
	for _, bad := range []SetupReadResponse{
		{Version: 2, Action: "plan"},
		{Version: 1, Action: "apply"},
		{Version: 1, Action: "plan", Ready: true},
		{Version: 1, Action: "status", Ready: true},
		{Version: 1, Action: "plan", ErrorCode: "DO-NOT-ECHO"},
		{Version: 1, Action: "plan", Ready: true, ErrorCode: "PLAN_REVIEW_REQUIRED"},
		{Version: 1, Action: "plan", ErrorCode: "PLAN_REVIEW_REQUIRED", Discovery: &Discovery{PrivateIssue: strings.Repeat("x", MaxDocumentBytes)}},
	} {
		buffer.Reset()
		if err := WriteSetupReadResponse(&buffer, bad); err == nil || buffer.Len() != 0 {
			t.Fatal("invalid/oversized contract written", err)
		}
	}
}

func FuzzSetupReadRequest(f *testing.F) {
	f.Add([]byte(`{"version":1,"discovery":{"clients":[]}}`))
	f.Add([]byte(`{"version":1,"discovery":{"clients":["claude-code"],"claude_code":{"override_home":"/Users/test/.claude"}}}`))
	f.Add([]byte(`{"version":1,"version":1}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		request, err := ReadSetupReadRequest(bytes.NewReader(data))
		if err == nil && request.Validate() != nil {
			t.Fatal("invalid read request decoded")
		}
	})
}
