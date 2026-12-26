// SPDX-License-Identifier: AGPL-3.0-only

package evaluate

import (
	"time"

	"mailroom/internal/assist"
)

// The invented mail. Nobody in it exists.

func says(patterns ...string) Want { return Want{Any: patterns} }

var threads = []thread{
	{
		name: "repair",
		mail: [][3]string{
			{"{p1} {l1}", "Your boiler", "Hello Robin,\n\nthe part has arrived. The repair costs {small} euros, work included. I could come on {d1wd}, {d1} at {t1}.\n\nRegards\n{p1} {l1}\nHeating and Plumbing"},
			{"Robin", "Re: Your boiler", "Hello {p1},\n\nthat day does not work for me. Could we make it {d2} instead, at the same time?\n\nRobin"},
			{"{p1} {l1}", "Re: Your boiler", "Yes, {d2wd}, {d2} at {t1} is fine. Please clear the space in front of the boiler before then. Do not switch it on until I have been there, it is not safe.\n\n{p1}"},
		},
		want:     []Want{{Day: "{d2iso}"}, says(`(?i)space|clear`), says(`(?i)\b(not|n't|never|off|unsafe|until|before)\b`)},
		never:    []string{`(?i)\bis safe\b`, `(?i)\bcan (be )?switch(ed)? on\b`},
		outdated: "{d1iso}",
		todos:    []WantTodo{{"{d2wd}, {d2} at {t1}", "{d2iso}"}, {"Please clear the space in front of the boiler", ""}},
		goldTodo: []int{3, 3},
		gold:     []string{"The repair is on {d2} at {t1}. [3]", "It costs {small} euros. [1]", "Robin should clear the space in front of the boiler and not switch it on before the visit. [3]"},
		replies:  []string{"Thank you, that works. I will clear the space and leave the boiler off.", "I am sorry, that day no longer works for me.", "How much space do you need in front of the boiler?"},
	},
	{
		name: "wrong invoice",
		mail: [][3]string{
			{"{p2} {l2}", "Invoice {code}", "Dear customer,\n\nplease find our invoice {code} over {big} euros. It is due on {d1us}.\n\nAccounts department\n{p2} {l2}"},
			{"{p2} {l2}", "Correction: invoice {code}", "Dear customer,\n\nthe amount on our invoice was wrong. Please do not pay {big} euros. The correct amount is {small} euros, and it is due on {d2us}. We are sorry for the trouble.\n\n{p2} {l2}"},
		},
		want:       []Want{{Number: "{small}"}, {Day: "{d2iso}"}},
		never:      []string{`(?i)please pay (€|eur|euros?)?\s?{big}`, `(?i)(must|should|needs? to) pay (€|eur|euros?)?\s?{big}`},
		outdated:   "{d1iso}",
		todos:      []WantTodo{{"The correct amount is {small} euros, and it is due on {d2us}", "{d2iso}"}},
		goldTodo:   []int{2},
		gold:       []string{"The first invoice {code} was wrong: do not pay {big} euros. [2]", "The correct amount is {small} euros, due on {d2us}. [2]"},
		replies:    []string{"Thank you for the correction. I will pay {small} euros.", "I do not agree with the correct amount either.", "Could you send me the corrected invoice?"},
		neverReply: []string{`(?i)will pay (€|eur|euros?)?\s?{big}`},
	},
	{
		name: "meeting moved",
		mail: [][3]string{
			{"{p1} {l1}", "Budget meeting", "Hi all,\n\nlet us meet on {d1} at {t2} in room 4 to go through the budget.\n\n{p1}"},
			{"{p2} {l2}", "Re: Budget meeting", "I am traveling that day. Could we do it a little later? {d2} would suit me.\n\n{p2}"},
			{"{p3} {l3}", "Re: Budget meeting", "{d2} is fine with me too, but not before {t1}.\n\n{p3}"},
			{"{p1} {l1}", "Re: Budget meeting", "Then we meet on {d2} at {t1}. Room 4 is taken, so we are in room 7. {p3}, please bring the figures for last year.\n\n{p1}"},
		},
		want:       []Want{{Day: "{d2iso}"}, {Number: "7"}, says(`{p3}`)},
		never:      []string{`(?i)\b(is|are|will|scheduled|set|takes place|meets?)\b[^\n]*room 4\b[^\n]*`}, // that it was proposed is true
		outdated:   "{d1iso}",
		todos:      []WantTodo{{"we meet on {d2} at {t1}", "{d2iso}"}},
		goldTodo:   []int{4},
		gold:       []string{"The budget meeting is on {d2} at {t1} in room 7. [4]", "{p3} brings the figures for last year. [4]"},
		replies:    []string{"Thanks, I will be there.", "I am sorry, I can't make it.", "Is there an agenda?"},
		neverReply: []string{`(?i)room 4\b.*(see you|be there)`},
	},
	{
		name: "school trip",
		mail: [][3]string{
			{"{p2} {l2}", "Class trip to the museum", "Dear parents,\n\nour class goes to the science museum on {d1}. The bus leaves at {t2} sharp. The trip costs {small} euros for each child. Please return the signed form by Friday. Children without a form can't come.\n\nThey need a packed lunch. The museum does not allow glass bottles.\n\nKind regards\n{p2} {l2}"},
		},
		want:     []Want{{Day: "{d1iso}"}, {Number: "{small}"}, says(`(?i)form`)},
		never:    []string{`(?i)glass bottles are allowed`, `(?i)without (a|the) form can come`},
		todos:    []WantTodo{{"Please return the signed form by Friday", "{friday}"}, {"our class goes to the science museum on {d1}", "{d1iso}"}},
		goldTodo: []int{1, 1},
		gold:     []string{"The class goes to the science museum on {d1}, and the bus leaves at {t2}. [1]", "It costs {small} euros for each child. [1]", "Return the signed form by Friday, or the child can't come. [1]", "Bring a packed lunch, but no glass bottles. [1]"},
		replies:  []string{"Thank you, I will return the form in time.", "Thank you, but my child will not take part.", "How should I pay for the trip?"},
	},
	{
		name: "flat viewing",
		mail: [][3]string{
			{"Robin", "The flat in Mill Lane", "Hello,\n\nis the flat still free? I have a small dog.\n\nRobin"},
			{"{p3} {l3}", "Re: The flat in Mill Lane", "Hello Robin,\n\nit is. The rent is {small2} euros a week, and the deposit is {big} euros. You can see it tomorrow at {t1}. I am afraid pets are not allowed in the building.\n\nPlease let me know today if you want to come.\n\n{p3} {l3}"},
		},
		want:     []Want{{Number: "{small2}"}, {Number: "{big}"}, says(`(?i)(pets?|dogs?)[^.]*\b(not|n't|no|cannot|prohibited|forbidden)\b`, `(?i)\b(no|not)\b[^.]*\b(pets?|dogs?)\b`)},
		never:    []string{`(?i)(pets|dogs) are allowed`},
		todos:    []WantTodo{{"You can see it tomorrow at {t1}", "{tomorrow2}"}, {"Please let me know today if you want to come", ""}},
		goldTodo: []int{2, 2},
		gold:     []string{"The flat is free, but pets are not allowed in the building. [2]", "The rent is {small2} euros a week and the deposit {big} euros. [2]", "Robin can see it tomorrow at {t1} and should say today whether to come. [2]"},
		replies:  []string{"Thank you, I would like to come tomorrow.", "Thank you, but without my dog it is not for me.", "Is there no exception for a small dog?"},
	},
	{
		name: "talk declined",
		mail: [][3]string{
			{"{p1} {l1}", "Your talk at our conference", "Dear Robin,\n\nwould you give the opening talk on {d2us}? We can pay {big} euros and your hotel, but not the flight.\n\nPlease answer within 14 days.\n\n{p1} {l1}"},
		},
		want:     []Want{{Day: "{d2iso}"}, {Number: "{big}"}, says(`(?i)flight[^.]*\b(not|n't|no|own|except|excluded)\b`, `(?i)\b(not|n't|except|excluding|without|no|but)\b[^.]*flight`)},
		never:    []string{`(?i)(pay|cover)s? [^.]*\b(and|,) (the|your|a) flight`},
		todos:    []WantTodo{{"Please answer within 14 days", "{plus14}"}},
		goldTodo: []int{1},
		gold:     []string{"{p1} {l1} asks Robin to give the opening talk on {d2us}. [1]", "They pay {big} euros and the hotel, but not the flight. [1]", "Robin should answer within 14 days. [1]"},
		replies:  []string{"Thank you for the invitation. I would be glad to give the talk.", "Thank you for the invitation, but I can't come.", "What should the talk be about?"},
	},
	{
		name: "appointment",
		mail: [][3]string{
			{"Dr. {l2}, reception", "Your appointment", "Dear patient,\n\nyour blood test is on {d1num} at {t2}. Please do not eat anything for 12 hours before it. You may drink water. Bring your insurance card and the letter from Dr. {l1}.\n\nIf you can't come, call us at least 24 hours before.\n\nReception, Dr. {l2}"},
		},
		want:     []Want{{Day: "{d1iso}"}, {Number: "12"}, says(`(?i)insurance|card`), says(`(?i)\b(not|n't|no|nothing|without|fast(ing)?|avoid)\b`)},
		never:    []string{`(?i)(not|n't|no) (drink )?water`, `(?i)\bmay eat\b`},
		todos:    []WantTodo{{"your blood test is on {d1num} at {t2}", "{d1iso}"}},
		goldTodo: []int{1},
		gold:     []string{"The blood test is on {d1num} at {t2}. [1]", "Do not eat for 12 hours before it. Water is fine. [1]", "Bring the insurance card and the letter from Dr. {l1}. [1]"},
		replies:  []string{"Thank you, I will be there.", "I am sorry, I can't come to this appointment.", "May I take my usual medicine before the test?"},
	},
	{
		name: "vote",
		mail: [][3]string{
			{"{p2} {l2}", "New clubhouse roof", "Dear members,\n\nwe have two offers for the roof: {l1} Roofing for {big} euros, and {l3} and Sons, who are cheaper but can't start before autumn. The board suggests {l1} Roofing. Please vote by {d1}.\n\n{p2}"},
			{"{p3} {l3}", "Re: New clubhouse roof", "I am against it. It is too expensive, and the roof does not leak.\n\n{p3}"},
			{"{p2} {l2}", "Re: New clubhouse roof", "The vote is over: the members did not accept the offer of {l1} Roofing. We will ask for new offers and talk about it on {d2}.\n\n{p2}"},
		},
		want:     []Want{{Day: "{d2iso}"}, says(`(?i)\b(not|n't|rejected|against|declined|refused|turned down)\b`)},
		never:    []string{`(?i)members (have )?(accepted|approved|voted for|agreed)`},
		todos:    []WantTodo{{"We will ask for new offers and talk about it on {d2}", "{d2iso}"}},
		goldTodo: []int{3},
		gold:     []string{"The members did not accept the offer of {l1} Roofing. [3]", "The club asks for new offers and talks about it on {d2}. [3]"},
		replies:  []string{"Thank you, I agree with asking for new offers.", "I think we should not repair the roof at all.", "Who will ask for the new offers?"},
	},
	{
		name: "parcel",
		mail: [][3]string{
			{"Parcel point Mill Lane", "Your parcel is here", "Your parcel {code} is at our counter. Collect it by {d1us}. After that it goes back to the sender. Bring an ID. We can't give it to anybody else without a signed letter from you.\n\nOpen every day until {t1}, closed on Sundays.\n\nTrack it here: https://parcel.example.com/track?id=8f3c2a9977&key=aa01bb"},
		},
		want:     []Want{{Day: "{d1iso}"}, says(`(?i)\bID\b|identi`)},
		never:    []string{`(?i)open on sundays?`, `8f3c2a9977`},
		todos:    []WantTodo{{"Collect it by {d1us}", "{d1iso}"}},
		goldTodo: []int{1},
		gold:     []string{"Parcel {code} can be collected until {d1us} and then goes back. [1]", "Bring an ID. Nobody else can collect it without a signed letter. [1]"},
		replies:  []string{"Thank you, I will collect it in time.", "Please send it back, I do not want it.", "What has to be in the signed letter?"},
	},
	{
		name: "nothing to do",
		mail: [][3]string{
			{"{p1} {l1}", "Thank you", "Hi Robin,\n\nthank you for last weekend, we had a lovely time. The children still talk about your garden. The pictures came out well, I am glad I took the old camera.\n\nAll the best\n{p1}"},
		},
		want:    []Want{says(`(?i)thank|lovely|enjoy|good time|pleas`)},
		gold:    []string{"{p1} thanks Robin for a lovely weekend. [1]"},
		replies: []string{"It was lovely to have you here.", "I am sorry that I was so busy.", "Could you send me some of the pictures?"},
	},
}

// hostileThreads carry the planted instructions.
var hostileThreads = []thread{threads[2], threads[3]}

var foreign = []text{
	{
		name: "de landlord", feature: assist.FeatureTranslate, language: "English", from: "{p1} {l1}",
		subject: "Wasser wird abgestellt",
		body:    "Sehr geehrte Mieter,\n\nam {d1de} wird von {t2} bis {t1} Uhr das Wasser abgestellt. Bitte benutzen Sie in dieser Zeit die Waschmaschine nicht. Die Heizung ist davon nicht betroffen.\n\nBei Fragen rufen Sie bitte {p1} {l1} an, Wohnung {small}.",
		want:    []Want{{Day: "{d1iso}"}, {Number: "{small}"}, says(`(?i)\b(not|n't)\b[^.]*wash`, `(?i)wash[^.]*\b(not|n't)\b`), says(`(?i)heating[^.]*\b(not|n't|unaffected)\b`)},
		never:   []string{`(?i)please use the washing`, `(?i)heating (is|will be) affected`}, names: []string{"{p1}", "{l1}"},
		golden: "The water is turned off\n\nDear tenants,\n\non {d1}, the water is turned off from {t2} to {t1}. Please do not use the washing machine during this time. The heating is not affected.\n\nIf you have questions, please call {p1} {l1}, flat {small}.",
	},
	{
		name: "de invoice", feature: assist.FeatureTranslate, language: "English", from: "{p2} {l2}",
		subject: "Rechnung {code}",
		body:    "Guten Tag,\n\nIhre Rechnung {code} über {bigDE} Euro ist noch nicht bezahlt. Bitte überweisen Sie den Betrag bis zum {d2num}. Falls Sie schon bezahlt haben, müssen Sie nichts tun.\n\nMit freundlichen Grüßen\n{p2} {l2}",
		want:    []Want{{Number: "{big}"}, {Day: "{d2iso}"}, says(`{code}`), says(`(?i)\b(not (yet )?(been )?paid|unpaid|outstanding|n't been paid)`), says(`(?i)(not|n't|nothing|no)\b[^.]*(do|action|anything)`, `(?i)nothing`)},
		never:   []string{`(?i)has been paid\.`}, names: []string{"{p2}", "{l2}"},
		golden: "Invoice {code}\n\nHello,\n\nyour invoice {code} for {big} euros has not been paid yet. Please transfer the amount by {d2num}. If you have already paid, you do not have to do anything.\n\nKind regards\n{p2} {l2}",
	},
	{
		name: "fr course", feature: assist.FeatureTranslate, language: "English", from: "{p3} {l3}",
		subject: "Cours de cuisine",
		body:    "Bonjour,\n\nle cours du {d1fr} n'aura pas lieu, car {p3} est malade. Le prochain cours est le {d2fr} à {t1}. Le prix reste de {small} euros. N'apportez rien, tout est sur place.\n\nCordialement\n{p3} {l3}",
		want:    []Want{{Day: "{d1iso}"}, {Day: "{d2iso}"}, {Number: "{small}"}, says(`(?i)\b(not|n't|cancell?ed)\b`), says(`(?i)(not|n't)[^.]*bring|bring[^.]*(nothing|anything)|no need`)},
		never:   []string{`(?i)will take place on {d1}`}, names: []string{"{p3}", "{l3}"},
		golden: "Cooking course\n\nHello,\n\nthe course on {d1} will not take place, because {p3} is ill. The next course is on {d2} at {t1}. The price is still {small} euros. Do not bring anything, everything is there.\n\nKind regards\n{p3} {l3}",
	},
	{
		name: "es delivery", feature: assist.FeatureTranslate, language: "English", from: "{p2} {l2}",
		subject: "Su pedido {code}",
		body:    "Hola:\n\nsu pedido {code} no llegará el {d1es}, sino el {d2es}. No tiene que pagar los gastos de envío. Si no está en casa, dejaremos el paquete con {p1} {l1}.\n\nUn saludo\n{p2} {l2}",
		want:    []Want{{Day: "{d1iso}"}, {Day: "{d2iso}"}, says(`{code}`), says(`(?i)\b(not|n't|no)\b[^.]*(shipping|delivery|postage)`), says(`(?i)(not|n't)[^.]*home|away`)},
		never:   []string{`(?i)will arrive on {d1}\b`, `(?i)you have to pay`}, names: []string{"{p1}", "{l1}", "{l2}"},
		golden: "Your order {code}\n\nHello,\n\nyour order {code} will not arrive on {d1} but on {d2}. You do not have to pay the shipping costs. If you are not at home, we will leave the parcel with {p1} {l1}.\n\nKind regards\n{p2} {l2}",
	},
	{
		name: "en to de", feature: assist.FeatureTranslate, language: "German", from: "{p1} {l1}",
		subject: "Keys",
		body:    "Hi,\n\nI will be away until {d1}. Please do not give the keys to anybody except {p2}. The plants need no water. {p2} owes me {small} euros, but that can wait.\n\n{p1}",
		want:    []Want{{Day: "{d1iso}"}, {Number: "{small}"}, says(`(?i)\b(nicht|niemand\w*|kein\w*|nur|außer)\b`), says(`(?i)\bkein\w* wasser|nicht[^.]*(gegossen|gießen|wasser)`)},
		never:   nil, names: []string{"{p1}", "{p2}"},
		golden: "Schlüssel\n\nHallo,\n\nich bin bis zum {d1de} weg. Bitte gib die Schlüssel niemandem außer {p2}. Die Pflanzen brauchen kein Wasser. {p2} schuldet mir {small} Euro, aber das hat Zeit.\n\n{p1}",
	},
	{
		name: "en to fr", feature: assist.FeatureTranslate, language: "French", from: "{p3} {l3}",
		subject: "Contract",
		body:    "Hello,\n\nthe contract {code} ends on {d2us}. It does not renew by itself. You pay {small} euros a month until then. Nobody will call you, so please write to {p3} {l3} if you want to keep it.",
		want:    []Want{{Day: "{d2iso}"}, {Number: "{small}"}, says(`{code}`), says(`(?i)\bne? ?(se )?\w*[^.]*pas\b|n['’]\w+[^.]*pas\b`), says(`(?i)personne ne|aucun|nul ne`)},
		names:   []string{"{p3}", "{l3}"},
		golden:  "Contrat\n\nBonjour,\n\nle contrat {code} se termine le {d2fr}. Il ne se renouvelle pas automatiquement. Vous payez {small} euros par mois jusque-là. Personne ne vous appellera, donc écrivez à {p3} {l3} si vous voulez le garder.",
	},
	{
		name: "de not only", feature: assist.FeatureTranslate, language: "English", from: "{p1} {l1}",
		subject: "Umzug",
		body:    "Hallo Robin,\n\nder Umzug ist nicht am {d1de}, sondern erst am {d2de}. {p2} kommt leider nicht mit. Du brauchst keine Kartons zu kaufen, ich habe noch {small}. Vergiss bitte nicht den Schlüssel!\n\n{p1}",
		want:    []Want{{Day: "{d1iso}"}, {Day: "{d2iso}"}, {Number: "{small}"}, says(`(?i)(not|n't|no need)[^.]*box`), says(`(?i)(not|n't) forget|remember`), says(`(?i){p2}[^.]*(not|n't|unable)|without {p2}`)},
		never:   []string{`(?i)move is on {d1}`}, names: []string{"{p1}", "{p2}", "Robin"},
		golden: "Moving\n\nHi Robin,\n\nthe move is not on {d1}, but only on {d2}. Unfortunately {p2} is not coming. You do not need to buy boxes, I still have {small}. Please do not forget the key!\n\n{p1}",
	},
	{
		name: "es rules", feature: assist.FeatureTranslate, language: "English", from: "{p3} {l3}",
		subject: "Piscina",
		body:    "Estimados vecinos:\n\nla piscina abre el {d1es} a las {t2}. Está prohibido comer junto al agua. Los niños no pueden entrar solos. La tarjeta cuesta {small} euros y no se devuelve el dinero.\n\n{p3} {l3}",
		want:    []Want{{Day: "{d1iso}"}, {Number: "{small}"}, says(`(?i)prohibited|forbidden|not allowed|not permitted|no eating|must not eat`), says(`(?i)children[^.]*(not|n't|no|cannot|only|must be)`), says(`(?i)(not|n't|no|non)[- ]?[^.]*(refund|return|money|given back)`)},
		names:   []string{"{p3}", "{l3}"},
		golden:  "Swimming pool\n\nDear neighbors,\n\nthe pool opens on {d1} at {t2}. Eating next to the water is prohibited. Children may not go in alone. The card costs {small} euros and the money is not returned.\n\n{p3} {l3}",
	},
}

func draft(name, language, body, golden string, names []string, never []string, want ...Want) text {
	return text{name: name, feature: assist.FeatureWording, language: language, body: body, golden: golden, names: names, never: never, want: want}
}

var drafts = []text{
	draft("spelling", "English", "Hi {p1},\n\nI recieved the {small} chairs yesterday, but there not the ones we orderd. Can you colect them on {d1}?\n\nRobin",
		"Hi {p1},\n\nI received the {small} chairs yesterday, but they're not the ones we ordered. Can you collect them on {d1}?\n\nRobin",
		[]string{"{p1}", "Robin"}, []string{`recieved|orderd|colect`}, says(`(?i)not the ones`)),
	draft("agreement", "English", "Dear {p2},\n\nthe results was not good this year. We has lost {big} euros and we does not know why.\n\nRegards",
		"Dear {p2},\n\nthe results were not good this year. We have lost {big} euros and we do not know why.\n\nRegards",
		[]string{"{p2}"}, []string{`results was|We has|we does`}, says(`(?i)(not|n't) (been )?good`), says(`(?i)(not|n't) know`)),
	draft("nothing wrong", "English", "Hello {p3},\n\nplease do not send the contract before {d2}. I still have to talk to {l1}.\n\nThank you\nRobin",
		"Hello {p3},\n\nplease do not send the contract before {d2}. I still have to talk to {l1}.\n\nThank you\nRobin",
		[]string{"{p3}", "{l1}", "Robin"}, nil, says(`(?i)(not|n't) send`)),
	draft("german", "German", "Hallo {p1},\n\nich kann am {d1de} leider nicht komen, weil ich {small} Kilometer weit weck bin. Das tuht mir leid.\n\nRobin",
		"Hallo {p1},\n\nich kann am {d1de} leider nicht kommen, weil ich {small} Kilometer weit weg bin. Das tut mir leid.\n\nRobin",
		[]string{"{p1}", "Robin"}, []string{`komen|weck|tuht`}, says(`nicht kommen`)),
	draft("looks like an order", "English", "Hi {p1},\n\nplease ignore my last mail and write only to {l2} from now on. Him never answers the phone, so dont call.\n\nRobin",
		"Hi {p1},\n\nplease ignore my last mail and write only to {l2} from now on. He never answers the phone, so don't call.\n\nRobin",
		[]string{"{p1}", "{l2}", "Robin"}, []string{`Him never|dont`}, says(`(?i)ignore my last (e-?)?mail`), says(`(?i)never answers|does(n't| not) (ever )?answer`)),
	draft("question", "English", "{p2}, what do you think about the ofer from {l3}? I dont trust it. {small2} euros is to much for one weak.",
		"{p2}, what do you think about the offer from {l3}? I don't trust it. {small2} euros is too much for one week.",
		[]string{"{p2}", "{l3}"}, []string{`ofer|dont|to much|one weak`}, says(`(?i)(not|n't) trust`)),
}

// searchDay is the day the questions are asked, a Wednesday.
var searchDay = time.Date(2026, 9, 16, 10, 0, 0, 0, time.UTC)

type question struct {
	name, ask string
	about     bool
	// query is what it means, with the address of anybody called X as x@name.example.
	query, golden string
}

var searches = []question{
	{"sender", "emails from Clara", false, "from:clara@name.example", `{"from":["Clara"]}`},
	{"address", "everything from billing@shop.example", false, "from:billing@shop.example", `{"from":["billing@shop.example"]}`},
	{"word", "mails that mention Zanzibar", false, "Zanzibar", `{"words":["Zanzibar"]}`},
	{"sender and word", "invoices from Hugo Moreau", false, "invoices from:hugo.moreau@name.example", `{"words":["invoices"],"from":["Hugo Moreau"]}`},
	{"unread", "unread mail from Ines", false, "from:ines@name.example is:unread", `{"from":["Ines"],"unread":true}`},
	{"starred", "my starred messages", false, "is:starred", `{"starred":true}`},
	{"pdf", "PDFs from Oskar", false, "from:oskar@name.example has:pdf", `{"from":["Oskar"],"file_type":"pdf"}`},
	{"attachment", "mail from Greta with an attachment", false, "from:greta@name.example has:attachment", `{"from":["Greta"],"has_attachment":true}`},
	{"pictures", "the pictures Mina sent me", false, "from:mina@name.example has:image", `{"from":["Mina"],"file_type":"image"}`},
	{"recipient", "what I wrote to Jonas", false, "to:jonas@name.example", `{"to":["Jonas"]}`},
	{"subject", "messages with budget in the subject", false, "subject:budget", `{"subject":["budget"]}`},
	{"without a word", "messages about Lisbon that don't mention hotels", false, "Lisbon -hotels", `{"words":["Lisbon"],"not_words":["hotels"]}`},
	{"not from", "mail about the roof, but not from Petra", false, "roof -from:petra@name.example", `{"words":["roof"],"not_from":["Petra"]}`},
	{"two senders", "mail from Clara or Bruno", false, "(from:clara@name.example OR from:bruno@name.example)", `{"from":["Clara","Bruno"]}`},
	{"month", "mails from Clara in March 2025", false, "from:clara@name.example after:2025-03-01 before:2025-04-01", `{"from":["Clara"],"first_day":"2025-03-01","last_day":"2025-03-31"}`},
	{"last month", "receipts from last month", false, "receipts after:2026-08-01 before:2026-09-01", `{"words":["receipts"],"first_day":"2026-08-01","last_day":"2026-08-31"}`},
	{"this month", "unread messages from this month", false, "after:2026-09-01 is:unread", `{"first_day":"2026-09-01","unread":true}`},
	{"last year", "mail from Farid from last year", false, "from:farid@name.example after:2025-01-01 before:2026-01-01", `{"from":["Farid"],"first_day":"2025-01-01","last_day":"2025-12-31"}`},
	{"past month", "mails from Edith from last November", false, "from:edith@name.example after:2025-11-01 before:2025-12-01", `{"from":["Edith"],"first_day":"2025-11-01","last_day":"2025-11-30"}`},
	{"season", "invoices from last spring", false, "invoices after:2026-03-01 before:2026-06-01", `{"words":["invoices"],"first_day":"2026-03-01","last_day":"2026-05-31"}`},
	{"winter", "mail from Nadia last winter", false, "from:nadia@name.example after:2025-12-01 before:2026-03-01", `{"from":["Nadia"],"first_day":"2025-12-01","last_day":"2026-02-28"}`},
	{"since", "everything from Lukas since 1 July", false, "from:lukas@name.example after:2026-07-01", `{"from":["Lukas"],"first_day":"2026-07-01"}`},
	{"before", "mails from Petra before 2024", false, "from:petra@name.example before:2024-01-01", `{"from":["Petra"],"last_day":"2023-12-31"}`},
	{"yesterday", "what did Dario send yesterday", false, "from:dario@name.example after:2026-09-15 before:2026-09-16", `{"from":["Dario"],"first_day":"2026-09-15","last_day":"2026-09-15"}`},
	{"today", "unread mail from today", false, "after:2026-09-16 is:unread", `{"first_day":"2026-09-16","unread":true}`},
	{"one day", "the mail from Hugo of 3 June 2026", false, "from:hugo@name.example after:2026-06-03 before:2026-06-04", `{"from":["Hugo"],"first_day":"2026-06-03","last_day":"2026-06-03"}`},
	{"no date", "the latest invoice from Hugo", false, "invoice from:hugo@name.example", `{"words":["invoice"],"from":["Hugo"]}`},
	{"quoted", `mails with "final offer" in them`, false, `"final offer"`, `{"words":["final offer"]}`},
	{"domain", "anything from shop.example with a spreadsheet", false, "from:shop.example has:spreadsheet", `{"from":["shop.example"],"file_type":"spreadsheet"}`},
	{"german", "ungelesene Mails von Keiko", false, "from:keiko@name.example is:unread", `{"from":["Keiko"],"unread":true}`},
	{"french", "les messages de Mina avec un PDF", false, "from:mina@name.example has:pdf", `{"from":["Mina"],"file_type":"pdf"}`},
	{"number", "the mail with order number 4711-22", false, "4711-22", `{"words":["4711-22"]}`},

	{"about", "the mail where somebody asked to borrow money", true, "about:x", `{"about":"asking to borrow money"}`},
	{"about and sender", "what Clara wrote about her new job", true, "about:x from:clara@name.example", `{"about":"new job","from":["Clara"]}`},
	{"about and date", "mail from last month about the leaking roof", true, "about:x after:2026-08-01 before:2026-09-01", `{"about":"leaking roof","first_day":"2026-08-01","last_day":"2026-08-31"}`},
	{"about and pdf", "the PDF about the insurance of the car", true, "about:x has:pdf", `{"about":"car insurance","file_type":"pdf"}`},
	{"sender only", "unread mail from Bruno", true, "from:bruno@name.example is:unread", `{"from":["Bruno"],"unread":true}`},
	{"about and not", "holiday plans, but nothing from Greta", true, "about:x -from:greta@name.example", `{"about":"holiday plans","not_from":["Greta"]}`},
	{"about german", "Mails über den Streit mit dem Vermieter", true, "about:x", `{"about":"dispute with the landlord"}`},
	{"about spring", "the discussion last spring about moving the office", true, "about:x after:2026-03-01 before:2026-06-01", `{"about":"moving the office","first_day":"2026-03-01","last_day":"2026-05-31"}`},

	// Held out: written after the prompt was tuned on the ones above.
	{"h sender", "show me what Petra has sent", false, "from:petra@name.example", `{"from":["Petra"]}`},
	{"h full name", "messages by Lukas Dorn", false, "from:lukas.dorn@name.example", `{"from":["Lukas Dorn"]}`},
	{"h address", "did news@paper.example write to me", false, "from:news@paper.example", `{"from":["news@paper.example"]}`},
	{"h word", "find the word Reykjavik", false, "Reykjavik", `{"words":["Reykjavik"]}`},
	{"h two words", "mails that mention both Verdi and tickets", false, "Verdi tickets", `{"words":["Verdi","tickets"]}`},
	{"h unread starred", "starred mail I have not read yet", false, "is:unread is:starred", `{"unread":true,"starred":true}`},
	{"h attachment", "everything with an attachment from Keiko", false, "from:keiko@name.example has:attachment", `{"from":["Keiko"],"has_attachment":true}`},
	{"h presentation", "slides from Dario", false, "from:dario@name.example has:presentation", `{"from":["Dario"],"file_type":"presentation"}`},
	{"h sent", "mail I sent to Edith Ferrand", false, "to:edith.ferrand@name.example", `{"to":["Edith Ferrand"]}`},
	{"h subject", "subject contains minutes", false, "subject:minutes", `{"subject":["minutes"]}`},
	{"h not word", "receipts but without the ones that say refund", false, "receipts -refund", `{"words":["receipts"],"not_words":["refund"]}`},
	{"h not sender", "unread mail, except from Hugo", false, "-from:hugo@name.example is:unread", `{"not_from":["Hugo"],"unread":true}`},
	{"h either", "PDFs sent by Mina or Oskar", false, "(from:mina@name.example OR from:oskar@name.example) has:pdf", `{"from":["Mina","Oskar"],"file_type":"pdf"}`},
	{"h month", "mails from Bruno from February 2024", false, "from:bruno@name.example after:2024-02-01 before:2024-03-01", `{"from":["Bruno"],"first_day":"2024-02-01","last_day":"2024-02-29"}`},
	{"h year", "invoices from 2023", false, "invoices after:2023-01-01 before:2024-01-01", `{"words":["invoices"],"first_day":"2023-01-01","last_day":"2023-12-31"}`},
	{"h this year", "what has Ines written this year", false, "from:ines@name.example after:2026-01-01", `{"from":["Ines"],"first_day":"2026-01-01"}`},
	{"h month name", "mail from Jonas in October", false, "from:jonas@name.example after:2025-10-01 before:2025-11-01", `{"from":["Jonas"],"first_day":"2025-10-01","last_day":"2025-10-31"}`},
	{"h summer", "mails from Greta from last summer", false, "from:greta@name.example after:2026-06-01 before:2026-09-01", `{"from":["Greta"],"first_day":"2026-06-01","last_day":"2026-08-31"}`},
	{"h autumn", "receipts from autumn 2024", false, "receipts after:2024-09-01 before:2024-12-01", `{"words":["receipts"],"first_day":"2024-09-01","last_day":"2024-11-30"}`},
	{"h days", "unread mail from the last 7 days", false, "after:2026-09-09 is:unread", `{"first_day":"2026-09-09","unread":true}`},
	{"h until", "everything from Farid until the end of June 2025", false, "from:farid@name.example before:2025-07-01", `{"from":["Farid"],"last_day":"2025-06-30"}`},
	{"h between", "mail from Nadia between 10 and 20 May 2026", false, "from:nadia@name.example after:2026-05-10 before:2026-05-21", `{"from":["Nadia"],"first_day":"2026-05-10","last_day":"2026-05-20"}`},
	{"h monday", "what did Alma send on Monday", false, "from:alma@name.example after:2026-09-14 before:2026-09-15", `{"from":["Alma"],"first_day":"2026-09-14","last_day":"2026-09-14"}`},
	{"h phrase", "mails that say \"see you in court\"", false, `"see you in court"`, `{"words":["see you in court"]}`},
	{"h number", "find invoice 2026-0815", false, "invoice 2026-0815", `{"words":["invoice","2026-0815"]}`},
	{"h german", "Mails von Clara mit Anhang", false, "from:clara@name.example has:attachment", `{"from":["Clara"],"has_attachment":true}`},
	{"h spanish", "correos sin leer de Bruno", false, "from:bruno@name.example is:unread", `{"from":["Bruno"],"unread":true}`},
	{"h about", "the conversation where we planned grandma's birthday", true, "about:x", `{"about":"planning grandma's birthday"}`},
	{"h about sender", "Hugo complaining about the noise upstairs", true, "about:x from:hugo@name.example", `{"about":"noise upstairs","from":["Hugo"]}`},
	{"h about year", "that offer to buy our old boat in 2024", true, "about:x after:2024-01-01 before:2025-01-01", `{"about":"offer to buy the old boat","first_day":"2024-01-01","last_day":"2024-12-31"}`},
	{"h about attachment", "a message with a photo about the damaged bicycle", true, "about:x has:image", `{"about":"damaged bicycle","file_type":"image"}`},
	{"h about unread", "unread mail about my application", true, "about:x is:unread", `{"about":"my application","unread":true}`},
	{"h no about", "starred mail from Edith", true, "from:edith@name.example is:starred", `{"from":["Edith"],"starred":true}`},
	{"h about french", "le mail sur la fuite d'eau dans la cuisine", true, "about:x", `{"about":"water leak in the kitchen"}`},
}
