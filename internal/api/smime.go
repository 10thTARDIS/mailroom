// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"mailroom/internal/mime"
	"mailroom/internal/pgpmail"
)

// smimeInfo is the Email `smime` property (urn:mailroom:pgp, revision 2, #431):
// which S/MIME form the message shows, so a reader can say what it is and what
// Mailroom does not do.
//
// ⚠ IT IS A LABEL, NEVER A VERDICT. Mailroom does not check S/MIME signatures
// and does not open S/MIME mail. There is deliberately no "verified" state, no
// signer name and no trust field here, so no client can show one by reading it.
type smimeInfo struct {
	// Form is "signed" (multipart/signed with a pkcs7 signature), "encrypted"
	// (pkcs7-mime, enveloped-data or unlabeled) or "opaqueSigned" (pkcs7-mime,
	// signed-data).
	Form string `json:"form"`
	// SignaturePartID is the partId of the signature part (smime.p7s) of a
	// "signed" message, so a client lists it as the signature rather than as an
	// ordinary attachment. Null for the other forms.
	SignaturePartID *string `json:"signaturePartId"`
}

// smimeFor classifies a message's own MIME tree. nil when it shows no S/MIME
// form. nodes carries the partIds assigned by assignPartIDs.
func smimeFor(root *mime.Structure, nodes map[*mime.Structure]*bodyNode) *smimeInfo {
	form, sig := pgpmail.ClassifySMIME(root)
	if form == pgpmail.SMIMENone {
		return nil
	}
	info := &smimeInfo{Form: string(form)}
	if sig != nil {
		if n := nodes[sig]; n != nil && n.partID != "" {
			id := n.partID
			info.SignaturePartID = &id
		}
	}
	return info
}
