// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"encoding/json"
	"strings"
	"testing"

	"mailroom/internal/store"
)

const smimeAPIHead = "From: a@example.com\r\nTo: b@example.com\r\nSubject: s\r\nMIME-Version: 1.0\r\n"

const smimeAPISigned = smimeAPIHead +
	"Content-Type: multipart/signed; protocol=\"application/pkcs7-signature\"; micalg=sha-256; boundary=B\r\n\r\n" +
	"--B\r\nContent-Type: text/plain\r\n\r\nHello there.\r\n" +
	"--B\r\nContent-Type: application/pkcs7-signature; name=smime.p7s\r\n" +
	"Content-Transfer-Encoding: base64\r\nContent-Disposition: attachment; filename=smime.p7s\r\n\r\nAAAA\r\n--B--\r\n"

func smimeAPIMail(ct string) string {
	return smimeAPIHead + "Content-Type: " + ct + "\r\nContent-Transfer-Encoding: base64\r\n\r\nAAAA\r\n"
}

// smimeProperty renders the Email `smime` property for raw the way Email/get
// does and returns it as the JSON a client receives.
func smimeProperty(t *testing.T, raw string) map[string]any {
	t.Helper()
	b := buildEmailBody([]byte(raw), hashOf(raw), bodyArgs{})
	obj := emailObject(store.EmailView{}, map[string]bool{"smime": true}, b)
	v, present := obj["smime"]
	if !present {
		t.Fatal("the smime property is missing from the Email object")
	}
	enc, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if string(enc) == "null" {
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal(enc, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestSMIMEPropertyOnePerForm(t *testing.T) {
	cases := []struct{ name, raw, form string }{
		{"signed", smimeAPISigned, "signed"},
		{"encrypted", smimeAPIMail(`application/pkcs7-mime; smime-type=enveloped-data; name=smime.p7m`), "encrypted"},
		{"opaque signed", smimeAPIMail(`application/pkcs7-mime; smime-type=signed-data; name=smime.p7m`), "opaqueSigned"},
	}
	for _, c := range cases {
		got := smimeProperty(t, c.raw)
		if got == nil || got["form"] != c.form {
			t.Errorf("%s: smime = %v, want form %q", c.name, got, c.form)
		}
	}
	if got := smimeProperty(t, smimeAPIHead+"Content-Type: text/plain\r\n\r\nhi\r\n"); got != nil {
		t.Errorf("an ordinary message has smime = %v, want null", got)
	}
}

// The signature part is named, so a client lists it as the signature; it is
// still an ordinary entry in `attachments` for anyone who wants the bytes.
func TestSMIMESignaturePartIsNamed(t *testing.T) {
	b := buildEmailBody([]byte(smimeAPISigned), hashOf(smimeAPISigned), bodyArgs{})
	if b.smime == nil || b.smime.SignaturePartID == nil {
		t.Fatalf("no signature part id: %+v", b.smime)
	}
	found := false
	for _, a := range b.attachment {
		if a["partId"] == *b.smime.SignaturePartID && a["name"] == "smime.p7s" {
			found = true
		}
	}
	if !found {
		t.Errorf("signaturePartId %q names no attachment called smime.p7s: %v", *b.smime.SignaturePartID, b.attachment)
	}
}

// NEGATIVE CONTROL (#431): Mailroom never checks an S/MIME signature, so the
// property must never carry a verdict, a signer or a trust field. If anyone adds
// one, this fails. The control half proves the walk would see such a key.
func TestSMIMENeverPresentedAsVerified(t *testing.T) {
	forbidden := []string{"verified", "state", "signer", "signedBy", "trusted", "trust", "valid", "fingerprint", "address"}
	banned := func(m map[string]any) []string {
		var hit []string
		for _, k := range forbidden {
			if _, ok := m[k]; ok {
				hit = append(hit, k)
			}
		}
		return hit
	}
	// Control: the check can see a verdict when one is there.
	if len(banned(map[string]any{"form": "signed", "verified": true})) == 0 {
		t.Fatal("CONTROL FAILED: the forbidden-key check does not see a verified field")
	}
	got := smimeProperty(t, smimeAPISigned)
	if got == nil {
		t.Fatal("a signed S/MIME message has no smime property")
	}
	if hit := banned(got); len(hit) != 0 {
		t.Errorf("a signed S/MIME message carries verdict fields %v: %v", hit, got)
	}
	for k, v := range got {
		if s, ok := v.(string); ok && strings.Contains(strings.ToLower(s), "verif") {
			t.Errorf("field %q says %q", k, s)
		}
	}
	// The same holds when the signed message is read by an AI assistant: the
	// property is the whole of what it can learn, and it is the same value.
	if got["form"] != "signed" {
		t.Errorf("form = %v", got["form"])
	}
}
