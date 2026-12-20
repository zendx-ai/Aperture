package domain

import (
	"encoding/json"
	"testing"
)

func TestWave2ActionDeclarations(t *testing.T) {
	for _, body := range []string{
		`{"type":"wait","condition":{"urlIncludes":"/ready"},"timeoutMs":100}`,
		`{"type":"wait","condition":{"text":"Ready","state":"visible"},"timeoutMs":60000}`,
		`{"type":"wait","condition":{"selector":"button","frames":["iframe"],"shadow":"open","state":"enabled"},"timeoutMs":100}`,
		`{"type":"hover","ref":"current"}`,
		`{"type":"select","selector":"select","values":[]}`,
		`{"type":"select","selector":"select","labels":["One"]}`,
		`{"type":"dialog","policy":"attention"}`,
	} {
		var action BrowserAction
		if err := json.Unmarshal([]byte(body), &action); err != nil {
			t.Errorf("%s: %v", body, err)
		}
	}
}
func TestWave2RejectsInvalidSettings(t *testing.T) {
	for _, body := range []string{
		`{"type":"wait","condition":{"urlIncludes":"ready","state":"visible"},"timeoutMs":100}`,
		`{"type":"wait","condition":{"text":"Ready","selector":"button","state":"visible"},"timeoutMs":100}`,
		`{"type":"wait","condition":{"selector":"button","state":"visible"},"timeoutMs":60001}`,
		`{"type":"wait","condition":{"text":"Ready","state":"enabled"},"timeoutMs":100}`,
		`{"type":"hover","selector":"button","ref":"current"}`,
		`{"type":"hover","ref":"current","frames":["iframe"]}`,
		`{"type":"select","selector":"select","values":["one","one"]}`,
		`{"type":"select","selector":"select","values":[],"labels":[]}`,
		`{"type":"dialog","policy":"allow"}`,
	} {
		var action BrowserAction
		if err := json.Unmarshal([]byte(body), &action); err == nil {
			t.Errorf("invalid action accepted: %s", body)
		}
	}
	for _, body := range []string{
		`{"type":"session.resume","sessionId":"s","to":"other"}`,
		`{"type":"session.observe","sessionId":"s","scope":{"ref":"r","selector":"button"}}`,
		`{"type":"session.observe","sessionId":"s","maxElements":0}`,
		`{"type":"session.evaluate","sessionId":"s","expression":"1","world":"isolated","timeoutMs":0,"requestId":"r"}`,
		`{"type":"session.evaluate","sessionId":"s","expression":"1","world":"other","requestId":"r"}`,
		`{"type":"session.start","profileId":"p","allowedOrigins":[]}`,
		`{"type":"session.start","profileId":"p","allowedOrigins":["https://user:password@example.test"]}`,
		`{"type":"outcome.reconcile","kind":"operation","id":"o","outcome":"success","reason":"review","expectedRevision":1,"requestId":"r"}`,
	} {
		var command Command
		if err := json.Unmarshal([]byte(body), &command); err == nil {
			t.Errorf("invalid command accepted: %s", body)
		}
	}
	var pick Command
	if err := json.Unmarshal([]byte(`{"type":"session.pick","sessionId":"s","ref":"r1","allowedOrigins":[]}`), &pick); err != nil {
		t.Errorf("session.pick with empty allowedOrigins was rejected: %v", err)
	}
	for _, body := range []string{
		`{"type":"session.pick","sessionId":"s","ref":"r1","allowedOrigins":["https://example.test/private?x=1"]}`,
		`{"type":"session.pick","sessionId":"s","ref":"r1","allowedOrigins":["https://example.test#frag"]}`,
		`{"type":"session.pick","sessionId":"s","ref":"r1","allowedOrigins":["https://user:pass@example.test"]}`,
		`{"type":"session.pick","sessionId":"s","ref":"r1","allowedOrigins":["https://a.test","https://a.test","https://a.test","https://a.test","https://a.test","https://a.test","https://a.test","https://a.test","https://a.test","https://a.test","https://a.test","https://a.test","https://a.test","https://a.test","https://a.test","https://a.test","https://a.test","https://a.test","https://a.test","https://a.test","https://a.test","https://a.test","https://a.test","https://a.test","https://a.test","https://a.test","https://a.test","https://a.test","https://a.test","https://a.test","https://a.test","https://a.test","https://a.test"]}`,
	} {
		var bad Command
		if err := json.Unmarshal([]byte(body), &bad); err == nil {
			t.Errorf("invalid session.pick allowedOrigins accepted: %s", body)
		}
	}
}
