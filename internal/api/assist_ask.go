// SPDX-License-Identifier: AGPL-3.0-only

package api

// The questions AI help can ask (#355-#359, ADR-068). Each method loads what may be read
// (assistRead), builds the prompt that internal/assist/evaluate measures, asks through
// assist.Service.Ask, and returns what ordinary code could read out of the answer.
// Nothing here changes anything or is kept.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/assist"
	"mailroom/internal/config"
	"mailroom/internal/mailtext"
	"mailroom/internal/mime"
	"mailroom/internal/pgpmail"
	"mailroom/internal/pgpmime"
	"mailroom/internal/store"
)

// Refusals a client has words for. They say nothing about the mail.
const (
	errAssistOff      = "assistOff"
	errAssistAskAgain = "assistAskAgain"
	errAssistBusy     = "assistBusy"
	errAssistFailed   = "assistFailed"
	errAssistNothing  = "assistNothingToRead"
)

func assistError(err error) *MethodError {
	var over *store.AIBudgetError
	switch {
	case errors.Is(err, assist.ErrOff):
		return &MethodError{Type: errAssistOff, Description: "AI help is off"}
	case errors.Is(err, assist.ErrAskAgain):
		return &MethodError{Type: errAssistAskAgain, Description: "the language model changed since the person agreed to it"}
	case errors.Is(err, assist.ErrBusy):
		return &MethodError{Type: errAssistBusy, Description: "another question of this person is being answered"}
	case errors.As(err, &over):
		return &MethodError{Type: errOverQuota, Description: "over the daily limit for AI help until " + jmapDate(over.FreeAt)}
	case errors.Is(err, assist.ErrProvider), errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return &MethodError{Type: errAssistFailed, Description: "the language model gave no answer that can be used"}
	}
	slog.Error("ai help", "err", err)
	return &MethodError{Type: errServerFail, Description: "the question could not be asked"}
}

// assistLeftOut counts messages of a conversation that were not sent, by reason.
type assistLeftOut struct {
	Encrypted  int `json:"encrypted"`
	Junk       int `json:"junk"`
	Unreadable int `json:"unreadable"`
	TooLong    int `json:"tooLong"`
}

type assistMail struct {
	ids      []ulid.ULID
	messages []assist.Message
	left     assistLeftOut
	cut      bool
}

// assistRead is the only place that takes mail out of the store for a language model.
// Mail that arrived encrypted, also when it can be opened, and mail in Junk stay here
// (ADR-068 section 2).
func (a *API) assistRead(ctx context.Context, userID, id ulid.ULID, thread bool, loc *time.Location) (assistMail, *MethodError) {
	var out assistMail
	if a.raw == nil {
		return out, &MethodError{Type: errAssistNothing}
	}
	var list []store.AIMessage
	own := map[ulid.ULID]bool{}
	if mErr := a.withUserTx(ctx, userID, func(tx *store.UserTx) *MethodError {
		var err error
		if list, out.cut, err = tx.AIMessages(ctx, id, thread); err != nil {
			return &MethodError{Type: errServerFail, Description: err.Error()}
		}
		if !thread {
			return nil
		}
		// In a conversation it matters who said what. A sender can write any From, so only
		// where a message is says that it is the reader's own (AuthSelfFacts).
		self, err := tx.AuthSelfFacts(ctx)
		if err != nil {
			return &MethodError{Type: errServerFail, Description: err.Error()}
		}
		ids := make([]ulid.ULID, len(list))
		for i, m := range list {
			ids[i] = m.ID
		}
		in, err := tx.LiveMailboxIDs(ctx, ids)
		if err != nil {
			return &MethodError{Type: errServerFail, Description: err.Error()}
		}
		for id, mailboxes := range in {
			own[id] = self.IsSelf(mailboxes)
		}
		return nil
	}); mErr != nil {
		return out, mErr
	}
	for _, m := range list {
		if m.Junk {
			out.left.Junk++
			continue
		}
		raw, err := a.raw.ReadRaw(ctx, userID, m.ContentHash)
		if err != nil {
			slog.ErrorContext(ctx, "ai help: cannot read a message", "user_id", userID.String(), "message_id", m.ID.String(), "err", err)
			out.left.Unreadable++
			continue
		}
		text, encrypted := assistText(raw)
		if encrypted {
			out.left.Encrypted++
			continue
		}
		from := m.FromName
		if strings.TrimSpace(from) == "" {
			from, _, _ = strings.Cut(m.FromAddress, "@") // the address itself is not sent
		}
		out.ids = append(out.ids, m.ID)
		out.messages = append(out.messages, assist.Message{From: from, Own: own[m.ID], Date: m.ReceivedAt.In(loc), Subject: m.Subject, Text: text})
	}
	if len(out.messages) == 0 {
		why := "there is no such message that AI help may read"
		if out.left.Encrypted > 0 {
			why = "encrypted mail is not sent to a language model"
		} else if out.left.Junk > 0 {
			why = "mail in Junk is not sent to a language model"
		}
		return out, &MethodError{Type: errAssistNothing, Description: why}
	}
	return out, nil
}

// assistText is the text a person sees of a message, or encrypted when any of it was.
func assistText(raw []byte) (text string, encrypted bool) {
	if pgpmime.IsEncrypted(raw) {
		return "", true
	}
	parsed, _ := mime.ParseBytes(raw)
	if parsed == nil || parsed.Structure == nil {
		return "", false
	}
	nodes := assignPartIDs(parsed.Structure, "", "")
	var plain, html, attached []*bodyNode
	parseStructure([]*mime.Structure{parsed.Structure}, nodes, "", false, &plain, &html, &attached)
	if form, _ := pgpmail.ClassifySMIME(parsed.Structure); form == pgpmail.SMIMEEncryptedForm {
		return "", true
	}
	if hasEncryptedPart(parsed.Structure) {
		return "", true
	}
	for _, n := range slices.Concat(plain, html) {
		if n.st != nil && bytes.Contains(n.st.Data, []byte("-----BEGIN PGP MESSAGE-----")) {
			return "", true
		}
	}
	// The HTML version where there is one, because that is what people are shown. The plain
	// one beside it can say something else, and nobody would see it.
	var parts []string
	for _, n := range html {
		if n.st == nil || !strings.HasPrefix(n.st.ContentType, "text/") {
			continue
		}
		t := string(n.st.Data)
		if n.st.ContentType == "text/html" {
			t = mailtext.FromHTML(SanitizeHTML(t))
		}
		if strings.TrimSpace(t) != "" {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, "\n\n"), false
}

// hasEncryptedPart looks for encryption below the top, as in a forwarded message.
func hasEncryptedPart(st *mime.Structure) bool {
	switch st.ContentType {
	case "multipart/encrypted", "application/pgp-encrypted", "application/pkcs7-mime", "application/x-pkcs7-mime":
		return true
	}
	return slices.ContainsFunc(st.SubParts, hasEncryptedPart)
}

// assistArgs are the arguments of all six methods. Each uses some of them.
type assistArgs struct {
	EmailID  string `json:"emailId"`
	ThreadID string `json:"threadId"`
	Language string `json:"language"`
	TimeZone string `json:"timeZone"`
	Text     string `json:"text"`
}

// assistLanguages are the languages an answer can be in, by tag, with the name that a
// model knows it by. A client can't put words of its own into a prompt this way.
var assistLanguages = map[string]string{
	"ar": "Arabic", "bg": "Bulgarian", "cs": "Czech", "da": "Danish", "de": "German", "el": "Greek", "en": "English",
	"es": "Spanish", "et": "Estonian", "fi": "Finnish", "fr": "French", "he": "Hebrew", "hi": "Hindi", "hr": "Croatian",
	"hu": "Hungarian", "id": "Indonesian", "it": "Italian", "ja": "Japanese", "ko": "Korean", "lt": "Lithuanian",
	"lv": "Latvian", "nb": "Norwegian", "nl": "Dutch", "pl": "Polish", "pt": "Portuguese", "ro": "Romanian",
	"ru": "Russian", "sk": "Slovak", "sl": "Slovenian", "sv": "Swedish", "th": "Thai", "tr": "Turkish",
	"uk": "Ukrainian", "vi": "Vietnamese", "zh": "Chinese",
}

// maxAssistText bounds a draft or a question that a client sends.
const (
	maxAssistDraft    = 20_000
	maxAssistQuestion = 500
)

// assistAsk is what the methods have in common: who may call, the arguments, and the
// person's model.
func (a *API) assistAsk(ctx context.Context, userID ulid.ULID, method string, rawArgs json.RawMessage) (assistArgs, *time.Location, config.AIProvider, *MethodError) {
	var args assistArgs
	loc := time.UTC
	if mErr := a.assistCall(ctx, userID, method, rawArgs, &args); mErr != nil {
		return args, loc, config.AIProvider{}, mErr
	}
	if args.TimeZone != "" {
		l, err := time.LoadLocation(args.TimeZone)
		if err != nil || args.TimeZone == "Local" {
			return args, loc, config.AIProvider{}, &MethodError{Type: errInvalidArguments, Description: "timeZone must be an IANA time zone name such as Europe/London"}
		}
		loc = l
	}
	m, err := a.assist.Model(ctx, userID)
	if err != nil {
		return args, loc, m, assistError(err)
	}
	return args, loc, m, nil
}

func assistID(name, v string) (ulid.ULID, *MethodError) {
	id, err := ulid.ParseStrict(v)
	if err != nil {
		return id, &MethodError{Type: errInvalidArguments, Description: name + " is not an id"}
	}
	return id, nil
}

func assistLanguage(tag string) (string, *MethodError) {
	base, _, _ := strings.Cut(strings.ToLower(tag), "-")
	if base == "no" || base == "nn" {
		base = "nb"
	}
	name, ok := assistLanguages[base]
	if !ok {
		return "", &MethodError{Type: errInvalidArguments, Description: "language is not one AI help can answer in"}
	}
	return name, nil
}

// material puts mail into a prompt as far as it fits, and counts what did not.
func (r *assistMail) material(m config.AIProvider, prompt func(assist.Material) assist.Prompt, most int64) assist.Material {
	empty := prompt(assist.Material{})
	room := assist.Room(m, empty.System+empty.User, empty.MaxTokens)
	if most > 0 {
		room = min(room, most)
	}
	mat := assist.NewMaterial(r.messages, room)
	r.left.TooLong = len(r.messages) - len(mat.Sent)
	r.cut = r.cut || mat.Cut
	return mat
}

// assistFrom is what every answer about mail carries.
type assistFrom struct {
	AccountID string `json:"accountId"`
	// Provider and IsExternal say who wrote the answer.
	Provider   string `json:"provider"`
	IsExternal bool   `json:"isExternal"`
	// IsCut: something of the mail or the end of the answer is missing.
	IsCut bool `json:"isCut"`
}

func assistOf(userID ulid.ULID, m config.AIProvider, cut bool) assistFrom {
	return assistFrom{AccountID: userID.String(), Provider: m.Name, IsExternal: !m.Local, IsCut: cut}
}

type assistPoint struct {
	Text    string  `json:"text"`
	EmailID *string `json:"emailId"`
}

func (a *API) assistSummarize(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	args, loc, m, mErr := a.assistAsk(ctx, userID, "Assist/summarize", rawArgs)
	if mErr != nil {
		return nil, mErr
	}
	id, mErr := assistID("threadId", args.ThreadID)
	if mErr != nil {
		return nil, mErr
	}
	language, mErr := assistLanguage(args.Language)
	if mErr != nil {
		return nil, mErr
	}
	mail, mErr := a.assistRead(ctx, userID, id, true, loc)
	if mErr != nil {
		return nil, mErr
	}
	prompt := func(mat assist.Material) assist.Prompt { return assist.SummaryPrompt(mat, language) }
	mat := mail.material(m, prompt, 0)
	answer, err := a.assist.Ask(ctx, userID, assist.Question{Feature: assist.FeatureSummary, Messages: len(mat.Sent), Prompt: prompt(mat)}, nil)
	if err != nil {
		return nil, assistError(err)
	}
	points, dropped := assist.Summary(answer.Text, mail.messages, mat)
	if len(points) == 0 {
		return nil, assistError(assist.ErrUnreadable)
	}
	out := []assistPoint{}
	for _, p := range points {
		ap := assistPoint{Text: p.Text}
		if p.Message >= 0 {
			s := mail.ids[p.Message].String()
			ap.EmailID = &s
		}
		out = append(out, ap)
	}
	return mustMarshal(struct {
		assistFrom
		Points []assistPoint `json:"points"`
		// Dropped is how many lines were left out for a date or number that is not in the mail.
		Dropped int           `json:"dropped"`
		Read    int           `json:"messagesRead"`
		LeftOut assistLeftOut `json:"leftOut"`
	}{assistOf(userID, m, mail.cut || answer.Cut), out, dropped, len(mat.Sent), mail.left}), nil
}

type assistTodo struct {
	Quote string `json:"quote"`
	// Date is a day, or a time with HasTime, in the caller's time zone.
	Date     *string `json:"date"`
	HasTime  bool    `json:"hasTime"`
	IsUnsure bool    `json:"isUnsure"`
}

func (a *API) assistFindDates(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	args, loc, m, mErr := a.assistAsk(ctx, userID, "Assist/findDates", rawArgs)
	if mErr != nil {
		return nil, mErr
	}
	mail, mErr := a.assistOne(ctx, userID, args, loc)
	if mErr != nil {
		return nil, mErr
	}
	mat := mail.material(m, assist.DatesPrompt, 0)
	answer, err := a.assist.Ask(ctx, userID, assist.Question{Feature: assist.FeatureDates, Messages: 1, Prompt: assist.DatesPrompt(mat)}, nil)
	if err != nil {
		return nil, assistError(err)
	}
	todos, _, err := assist.Todos(answer.Text, mail.messages[0], mat)
	if err != nil {
		return nil, assistError(err)
	}
	out := []assistTodo{}
	for _, t := range todos {
		at := assistTodo{Quote: t.Quote, HasTime: t.HasTime, IsUnsure: t.Unsure}
		if !t.Day.IsZero() {
			s := t.Day.Format("2006-01-02")
			if t.HasTime {
				s = t.Day.Format("2006-01-02T15:04:05")
			}
			at.Date = &s
		}
		out = append(out, at)
	}
	return mustMarshal(struct {
		assistFrom
		Items []assistTodo `json:"items"`
	}{assistOf(userID, m, mail.cut || answer.Cut), out}), nil
}

func (a *API) assistOne(ctx context.Context, userID ulid.ULID, args assistArgs, loc *time.Location) (assistMail, *MethodError) {
	id, mErr := assistID("emailId", args.EmailID)
	if mErr != nil {
		return assistMail{}, mErr
	}
	return a.assistRead(ctx, userID, id, false, loc)
}

func (a *API) assistTranslate(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	args, loc, m, mErr := a.assistAsk(ctx, userID, "Assist/translate", rawArgs)
	if mErr != nil {
		return nil, mErr
	}
	language, mErr := assistLanguage(args.Language)
	if mErr != nil {
		return nil, mErr
	}
	mail, mErr := a.assistOne(ctx, userID, args, loc)
	if mErr != nil {
		return nil, mErr
	}
	prompt := func(mat assist.Material) assist.Prompt {
		p := assist.TranslatePrompt(mat, language)
		p.MaxTokens = m.MaxAnswerTokens
		return p
	}
	// No more than can be answered: a translation is about as long as its original.
	mat := mail.material(m, prompt, int64(m.MaxAnswerTokens))
	answer, err := a.assist.Ask(ctx, userID, assist.Question{Feature: assist.FeatureTranslate, Messages: 1, Prompt: prompt(mat)}, nil)
	if err != nil {
		return nil, assistError(err)
	}
	return a.assistTextAnswer(userID, m, answer, mail.cut)
}

func (a *API) assistTextAnswer(userID ulid.ULID, m config.AIProvider, answer assist.Answer, cut bool) (json.RawMessage, *MethodError) {
	text := assist.Plain(answer.Text)
	if text == "" {
		return nil, assistError(assist.ErrUnreadable)
	}
	return mustMarshal(struct {
		assistFrom
		Text string `json:"text"`
	}{assistOf(userID, m, cut || answer.Cut), text}), nil
}

func (a *API) assistDraftReplies(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	args, loc, m, mErr := a.assistAsk(ctx, userID, "Assist/draftReplies", rawArgs)
	if mErr != nil {
		return nil, mErr
	}
	mail, mErr := a.assistOne(ctx, userID, args, loc)
	if mErr != nil {
		return nil, mErr
	}
	mat := mail.material(m, assist.ReplyPrompt, 0)
	answer, err := a.assist.Ask(ctx, userID, assist.Question{Feature: assist.FeatureReply, Messages: 1, Prompt: assist.ReplyPrompt(mat)}, nil)
	if err != nil {
		return nil, assistError(err)
	}
	replies, err := assist.Replies(answer.Text)
	if err != nil {
		return nil, assistError(err)
	}
	return mustMarshal(struct {
		assistFrom
		Replies []string `json:"replies"`
	}{assistOf(userID, m, mail.cut || answer.Cut), replies}), nil
}

// assistImprove corrects a person's own text. The client sends only what they wrote:
// quoted mail in a draft can come from an encrypted message, and only the client can
// tell the two apart.
func (a *API) assistImprove(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	args, _, m, mErr := a.assistAsk(ctx, userID, "Assist/improve", rawArgs)
	if mErr != nil {
		return nil, mErr
	}
	if strings.TrimSpace(args.Text) == "" || len(args.Text) > maxAssistDraft {
		return nil, &MethodError{Type: errInvalidArguments, Description: "text must have 1 to 20000 bytes"}
	}
	p := assist.WordingPrompt(args.Text)
	if need := assist.EstimateTokens(args.Text); need > int64(m.MaxAnswerTokens) || need > assist.Room(m, p.System, p.MaxTokens) {
		// Half a corrected text would look like a whole one.
		return nil, &MethodError{Type: errRequestTooLarge, Description: "the text is too long for this language model"}
	}
	answer, err := a.assist.Ask(ctx, userID, assist.Question{Feature: assist.FeatureWording, Prompt: p}, nil)
	if err == nil && answer.Cut {
		err = assist.ErrUnreadable
	}
	if err != nil {
		return nil, assistError(err)
	}
	return a.assistTextAnswer(userID, m, answer, false)
}

// maxNameAddresses is how many addresses a name may stand for in a search.
const maxNameAddresses = 8

// assistSearch turns a question into a query a person could have typed.
func (a *API) assistSearch(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	args, loc, m, mErr := a.assistAsk(ctx, userID, "Assist/search", rawArgs)
	if mErr != nil {
		return nil, mErr
	}
	text := strings.Join(strings.FieldsFunc(args.Text, unicode.IsSpace), " ")
	if text == "" || len(text) > maxAssistQuestion {
		return nil, &MethodError{Type: errInvalidArguments, Description: "text must have 1 to 500 bytes"}
	}
	today, about := time.Now().In(loc), a.search != nil && a.search.FindsByMeaning()
	answer, err := a.assist.Ask(ctx, userID, assist.Question{Feature: assist.FeatureSearch, Prompt: assist.SearchPrompt(text, today, about)}, nil)
	if err != nil {
		return nil, assistError(err)
	}
	asked, err := assist.ReadAsked(answer.Text, today, about)
	if err != nil {
		return nil, assistError(err)
	}
	var query string
	if mErr := a.withUserTx(ctx, userID, func(tx *store.UserTx) *MethodError {
		var failed error
		query = asked.Query(func(name string) []string {
			found, err := tx.AddressesOfName(ctx, name, maxNameAddresses)
			if err != nil {
				failed = err
			}
			return found
		})
		if failed != nil {
			return &MethodError{Type: errServerFail, Description: failed.Error()}
		}
		return nil
	}); mErr != nil {
		return nil, mErr
	}
	return mustMarshal(struct {
		assistFrom
		Query string `json:"query"`
	}{assistOf(userID, m, false), query}), nil
}
