package domain

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestAccountCommandValidation(t *testing.T) {
	for _, tc := range []struct {
		name, envelope string
	}{
		{"missing profile", `{"type":"account.list"}`},
		{"list input", `{"type":"account.list","profileId":"p","input":{}}`},
		{"find profile", `{"type":"account.find","profileId":"p","input":{"platform":"Lab","username":"Tester"}}`},
		{"unknown top level", `{"type":"account.list","profileId":"p","private-fixture":true}`},
		{"duplicate top level", `{"type":"account.list","profileId":"p","profileId":"p"}`},
		{"null omit state", `{"type":"account.list","profileId":"p","omitState":null}`},
		{"unknown nested", accountEnvelope("save", `{"platform":"Lab","username":"Tester","private-fixture":true}`)},
		{"wrong field case", accountEnvelope("save", `{"Platform":"Lab","username":"Tester"}`)},
		{"duplicate field", accountEnvelope("save", `{"platform":"Lab","username":"Tester","username":"private-fixture"}`)},
		{"password field", accountEnvelope("save", `{"platform":"Lab","username":"Tester","password":"private-fixture"}`)},
		{"wrong field type", accountEnvelope("save", `{"platform":"Lab","username":{"private-fixture":true}}`)},
		{"null identifier", accountEnvelope("save", `{"platform":"Lab","username":"Tester","email":null}`)},
		{"null input", accountEnvelope("save", `null`)},
		{"array input", accountEnvelope("save", `[]`)},
		{"missing platform", accountEnvelope("find", `{"username":"private-fixture"}`)},
		{"blank platform", accountEnvelope("save", `{"platform":"   ","username":"Tester"}`)},
		{"blank identifiers", accountEnvelope("find", `{"platform":"Lab","username":" ","email":""}`)},
		{"line break before trim", accountEnvelope("save", `{"platform":"Lab\n","username":"Tester"}`)},
		{"unicode line separator", accountEnvelope("save", `{"platform":"Lab","username":"a\u2028b"}`)},
		{"control char", accountEnvelope("find", `{"platform":"Lab","username":"a\u0000b"}`)},
		{"display name", accountEnvelope("find", `{"platform":"Lab","email":"Fixture <private-fixture@example.test>"}`)},
		{"address wrapper", accountEnvelope("find", `{"platform":"Lab","email":"<private-fixture@example.test>"}`)},
		{"address list", accountEnvelope("save", `{"platform":"Lab","email":"private-fixture@example.test,other@example.test"}`)},
		{"bad address", accountEnvelope("save", `{"platform":"Lab","email":"private-fixture"}`)},
		{"id only", accountEnvelope("save", `{"platform":"Lab","username":"Tester","id":"a"}`)},
		{"revision only", accountEnvelope("save", `{"platform":"Lab","username":"Tester","expectedRevision":1}`)},
		{"blank id", accountEnvelope("save", `{"platform":"Lab","username":"Tester","id":"","expectedRevision":1}`)},
		{"nonpositive revision", accountEnvelope("remove", `{"id":"a","expectedRevision":0}`)},
		{"fractional revision", accountEnvelope("remove", `{"id":"a","expectedRevision":1.5}`)},
		{"remove by username", accountEnvelope("remove", `{"username":"private-fixture","expectedRevision":1}`)},
		{"mixed searches", accountEnvelope("find", `{"query":"Fixture","platform":"Lab","username":"Tester"}`)},
		{"empty query", accountEnvelope("find", `{"query":" "}`)},
		{"platform too long", accountEnvelope("save", fmt.Sprintf(`{"platform":%q,"username":"Tester"}`, strings.Repeat("界", 81)))},
		{"username too long", accountEnvelope("save", fmt.Sprintf(`{"platform":"Lab","username":%q}`, strings.Repeat("界", 161)))},
		{"email too long", accountEnvelope("save", fmt.Sprintf(`{"platform":"Lab","email":%q}`, strings.Repeat("a", 255)+"@example.test"))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var cmd Command
			err := json.Unmarshal([]byte(tc.envelope), &cmd)
			if err == nil {
				t.Fatal("accepted invalid account command")
			}
			if strings.Contains(err.Error(), "private-fixture") {
				t.Fatalf("validation echoed input: %v", err)
			}
		})
	}

	for _, tc := range []struct {
		cmd       string
		authority Authority
		want      AccountCommandInput
	}{
		{accountEnvelope("save", `{"platform":" LAB Portal ","username":" Tester ","email":" TESTER@example.test "}`), AuthorityAdmin, AccountCommandInput{Platform: "LAB Portal", Username: "Tester", Email: "TESTER@example.test"}},
		{accountEnvelope("save", `{"platform":"Lab","username":"Tester","id":"acct","expectedRevision":2}`), AuthorityAdmin, AccountCommandInput{Platform: "Lab", Username: "Tester", ID: "acct", ExpectedRevision: 2}},
		{accountEnvelope("remove", `{"id":"acct","expectedRevision":2}`), AuthorityAdmin, AccountCommandInput{ID: "acct", ExpectedRevision: 2}},
		{accountEnvelope("find", `{"platform":"Lab","email":"TESTER@example.test"}`), AuthorityRead, AccountCommandInput{Platform: "Lab", Email: "TESTER@example.test"}},
		{accountEnvelope("find", `{"query":" Test "}`), AuthorityHuman, AccountCommandInput{Query: "Test"}},
	} {
		var cmd Command
		if err := json.Unmarshal([]byte(tc.cmd), &cmd); err != nil {
			t.Fatal(err)
		}
		got, err := DecodeAccountCommandInput(cmd)
		if err != nil || got != tc.want || !cmd.OmitState || CommandAuthorityFor(cmd) != tc.authority {
			t.Fatalf("account command decoded to %+v, authority %s, omitState %t, error %v", got, CommandAuthorityFor(cmd), cmd.OmitState, err)
		}
	}
}

func accountEnvelope(action, input string) string {
	profile := `,"profileId":"p"`
	if action == "find" {
		profile = ""
	}
	return fmt.Sprintf(`{"type":"account.%s"%s,"omitState":true,"input":%s}`, action, profile, input)
}
