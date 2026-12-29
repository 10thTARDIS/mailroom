// SPDX-License-Identifier: AGPL-3.0-only

package kind

import "testing"

func TestSignIn(t *testing.T) {
	for _, f := range []Facts{
		{Subject: "Your sign-in code"},
		{Subject: "Your Example login code is 482913"},
		{Subject: "482913 is your verification code"},
		{Subject: "Example: 123-456 is your one-time passcode"},
		{Subject: "Sign in to Example News"},
		{Subject: "Your magic link"},
		{Subject: "Verify your email address"},
		{Subject: "Your Example login link"},
		{Subject: "Welcome to Example", Preview: "Thank you for signing up! Your verification code is: 482913"},
		{Subject: "Reset your Example password"},
		{Subject: "Welcome back!", Preview: "Your code is 482913. Use it to sign in to Example. It expires in 10 minutes."},
		{Subject: "Your login code: 482913", ListUnsubscribe: "<https://news.example/u>"},
		{Subject: "Ihr Bestätigungscode"},
		{Subject: "Votre code de vérification"},
		{Subject: "Tu código de verificación es 482913"},
	} {
		if !SignIn(f) {
			t.Errorf("not recognized: %+v", f)
		}
	}
	for _, f := range []Facts{
		{},
		{Subject: "The week in short", ListID: "weekly.news.example"},
		{Subject: "How thieves steal your sign-in code", ListUnsubscribe: "<https://news.example/u>"},
		{Subject: "How thieves steal your sign-in code", ListID: "weekly.news.example", Preview: "In 2024 a login code was stolen every minute."},
		{Subject: "Re: Your sign-in code", IsReply: true},
		{Subject: "Your discount code 482913", Preview: "Sign in to use it."},
		{Subject: "Use promo code 2024 today"},
		{Subject: "Order 482913 has shipped"},
		{Subject: "Your booking code is 482913", Preview: "Log in to manage your trip."},
		{Subject: "New sign-in from Firefox on Linux"},
		{Subject: "New login to your Example account"},
		{Subject: "New sign-in to your account detected"},
		{Subject: "Password reset service: security questions complete"},
		{Subject: "Important password reset information"},
		{Subject: "Your password reset was successful"},
		{Subject: "Your password was changed"},
		{Subject: "Security update for your account"},
		{Subject: "Lunch?", Preview: "The door code is 4821, see you at 12."},
		{Subject: "Invoice 482913"},
		{Subject: "Notes on the source code review"},
	} {
		if SignIn(f) {
			t.Errorf("taken for a sign-in code: %+v", f)
		}
	}
}

func TestASignInCodeIsAStreamOfItsOwn(t *testing.T) {
	if got := StreamFor(Facts{Subject: "Your sign-in code"}); got != Code {
		t.Errorf("a code is in the stream %q", got)
	}
	if got := StreamFor(Facts{Subject: "Your receipt from Example"}); got != Event {
		t.Errorf("a receipt is in the stream %q", got)
	}
}

func TestHasSignInCode(t *testing.T) {
	for want, facts := range map[bool][]Facts{
		true: {
			{Subject: "482913 is your verification code"},
			{Subject: "Your sign-in code", Preview: "Here is your code: 482913"},
		},
		false: {
			{Subject: "Verify your account", Preview: "Follow this link to keep your account."},
			{Subject: "Reset your password"},
			{Subject: "Sign in to Example"},
		},
	} {
		for _, f := range facts {
			if got := HasSignInCode(f); got != want {
				t.Errorf("HasSignInCode(%+v) = %v", f, got)
			}
			if !SignIn(f) {
				t.Errorf("not recognized: %+v", f)
			}
		}
	}
}
