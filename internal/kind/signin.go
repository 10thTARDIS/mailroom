// SPDX-License-Identifier: AGPL-3.0-only

package kind

import (
	"regexp"
	"strings"
)

// SIGN-IN CODES (#628). A code, a sign-in link or a password reset that somebody has
// just asked for. It is wanted at once and for a few minutes, whoever sent it, so it
// is told apart from the sender's other mail.
//
// The words are English, with the commonest forms of German, French and Spanish. A
// code in another language is ordinary mail, as it was before.

var (
	// signInPhrase is a subject or a first line that is about nothing else.
	signInPhrase = regexp.MustCompile(
		`\b(sign[- ]?in|log[- ]?in|verification|security|access|authenti(cation|cator)|one[- ]time|two[- ]factor|2fa|confirmation|activation|temporary|single[- ]use) (code|pin|passcode|password|link)\b` +
			`|\bmagic (sign[- ]?in |log[- ]?in )?link\b` +
			`|^(sign|log)[- ]?in to (your )?\S+.{0,40}$` +
			`|\blink to (sign|log)[- ]?in\b` +
			`|\b(verify|confirm) your (e-?mail|account|identity|sign[- ]?in|log[- ]?in|device|new device)\b` +
			`|\breset your .{0,30}password\b|\bpassword reset\b` +
			`|\b(bestätigungs|anmelde|einmal|sicherheits|verifizierungs)-?code\b|\bpasswort zurücksetzen\b` +
			`|\bcode de (connexion|vérification|sécurité)\b|\bcódigo de (verificación|acceso|seguridad)\b`)
	// afterward is about something that has happened: an alert about a sign-in, or a
	// password that was changed. There is nothing to do with it right away.
	afterward = regexp.MustCompile(`\b(new|recent|unusual|suspicious) (sign|log)[- ]?in\b|\b(detected|changed|completed?|successful|successfully|information)\b|\bsecurity questions\b`)
	// codeWithNumber is a code next to the word for it, in either order.
	codeWithNumber = regexp.MustCompile(
		`\b(code|passcode|pin|otp|código)\b[^0-9]{0,40}\b(\d{4,8}|\d{3}[- ]\d{3})\b` +
			`|\b(\d{4,8}|\d{3}[- ]\d{3})\b[^0-9]{0,40}\b(code|passcode|pin|otp|código)\b`)
	// statedCode hands the code over: "your code is 482913", "code: 482913".
	statedCode = regexp.MustCompile(
		`\b(code|passcode|pin|otp|código)( is|:| es)?:? {0,3}(\d{4,8}|\d{3}[- ]\d{3})\b|\b(\d{4,8}|\d{3}[- ]\d{3}) (is|es) (your|tu|su)\b`)
	// signInWord has to be near a number for the text to be about signing in.
	signInWord = regexp.MustCompile(`\b(sign(ing)?[- ]?in|log(ging)?[- ]?in|verif\w+|authenti\w+|one[- ]time|2fa|two[- ]factor|passcode|otp|security code|access code|confirm your)\b`)
	// otherCode is a code for something else.
	otherCode = regexp.MustCompile(`\b(discount|promo(tional|tion)?|coupon|voucher|gift|referral|invite|invitation|offer|sale|off|zip|postal|qr|source|order|tracking|booking|delivery|pickup|dress|bar|building|error)[- ]?codes?\b|\d% off|\bcode of conduct\b`)
)

// SignIn reports whether the message is a sign-in code, a sign-in link or a password
// reset.
func SignIn(f Facts) bool {
	subject, preview := strings.ToLower(f.Subject), strings.ToLower(f.Preview)
	if f.IsReply || otherCode.MatchString(subject) {
		return false // somebody writes about one, or it is for something else
	}
	if f.ListID != "" || f.ListUnsubscribe != "" {
		// A newsletter can be about sign-in codes. A message that is one hands it over.
		return HasSignInCode(f) && (statedCode.MatchString(subject) || statedCode.MatchString(preview))
	}
	return HasSignInCode(f) || signInPhrase.MatchString(subject) && !afterward.MatchString(subject)
}

// HasSignInCode reports whether the code itself can be seen, in the subject or at the
// start of the text. A message without one asks the reader to follow a link.
func HasSignInCode(f Facts) bool {
	subject, preview := strings.ToLower(f.Subject), strings.ToLower(f.Preview)
	if f.IsReply || otherCode.MatchString(subject) || !signInWord.MatchString(subject+" "+preview) {
		return false
	}
	return codeWithNumber.MatchString(subject) || codeWithNumber.MatchString(preview) && !otherCode.MatchString(preview)
}
