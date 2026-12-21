// SPDX-License-Identifier: AGPL-3.0-only

package pgpmail

import (
	"strings"

	"mailroom/internal/mime"
)

// SMIMEForm is which S/MIME shape a message has, as the SENDER labels it.
// Mailroom does not check S/MIME signatures and does not open S/MIME mail, so
// none of these is a verified fact. The names are the values of the Email
// `smime` property (urn:mailroom:pgp).
type SMIMEForm string

const (
	// SMIMENone: the message shows no S/MIME form the reader needs to explain.
	SMIMENone SMIMEForm = ""
	// SMIMESignedForm: multipart/signed with protocol=application/pkcs7-signature.
	// The body is readable and the signature is a separate part.
	SMIMESignedForm SMIMEForm = "signed"
	// SMIMEEncryptedForm: application/pkcs7-mime that is enveloped-data, has no
	// smime-type, or is named smime.p7m.
	SMIMEEncryptedForm SMIMEForm = "encrypted"
	// SMIMEOpaqueSignedForm: application/pkcs7-mime labeled smime-type=signed-data.
	SMIMEOpaqueSignedForm SMIMEForm = "opaqueSigned"
)

// ClassifySMIME reports the S/MIME form of a message's own MIME tree: the
// outermost form found, so an encrypted message that wraps a signed one is
// "encrypted". For the signed form it also returns the signature leaf (the
// application/pkcs7-signature part), or nil when the container has none.
//
// It reads the same labels as `mailroom-admin smime-report`. A pkcs7-mime part
// with any other smime-type (certs-only, compressed-data) is not explained:
// the reader would have to guess, so it returns SMIMENone. Nothing is verified,
// decrypted or fetched here, and the smime-type label is the sender's claim.
func ClassifySMIME(root *mime.Structure) (SMIMEForm, *mime.Structure) {
	return classifySMIMENode(root)
}

func classifySMIMENode(n *mime.Structure) (SMIMEForm, *mime.Structure) {
	if n == nil {
		return SMIMENone, nil
	}
	switch strings.ToLower(strings.TrimSpace(n.ContentType)) {
	case "application/pkcs7-mime", "application/x-pkcs7-mime":
		switch strings.ToLower(strings.TrimSpace(n.Params["smime-type"])) {
		case "enveloped-data":
			return SMIMEEncryptedForm, nil
		case "signed-data":
			return SMIMEOpaqueSignedForm, nil
		case "":
			return SMIMEEncryptedForm, nil
		}
		if strings.EqualFold(strings.TrimSpace(n.Filename), "smime.p7m") {
			return SMIMEEncryptedForm, nil
		}
	case "multipart/signed":
		switch strings.ToLower(strings.TrimSpace(n.Params["protocol"])) {
		case "application/pkcs7-signature", "application/x-pkcs7-signature":
			var sig *mime.Structure
			for _, c := range n.SubParts {
				switch strings.ToLower(strings.TrimSpace(c.ContentType)) {
				case "application/pkcs7-signature", "application/x-pkcs7-signature":
					if sig == nil {
						sig = c
					}
				}
			}
			return SMIMESignedForm, sig
		}
	}
	for _, c := range n.SubParts {
		if f, s := classifySMIMENode(c); f != SMIMENone {
			return f, s
		}
	}
	return SMIMENone, nil
}
