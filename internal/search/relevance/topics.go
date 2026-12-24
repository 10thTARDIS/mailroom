// SPDX-License-Identifier: AGPL-3.0-only

package relevance

// The judged part of the corpus: 24 subjects a person's mail might really be
// about, each written by hand. Everybody and everything here is invented, and
// every address is in a domain reserved for examples (RFC 2606, RFC 6761).
//
// ⚠ HOW TO ADD ONE. The about queries must share NO word with any message that
// answers them, not even another form of the same word ("repair", "repaired").
// TestAboutQueriesShareNoWordWithTheirAnswers enforces that. Write the messages
// first, in the words their sender would use, and then ask for them in the
// words of someone who has forgotten those.

// letter is one hand-written message.
type letter struct {
	from    string // display name
	addr    string
	subject string
	body    string
}

// lookup is an exact query and the letters (by position in its topic) that
// answer it. Which of the topic's other messages also answer it (the reply that
// quotes a letter, the family letter that mentions it) is declared too, because
// a judgement nobody wrote down cannot be checked.
type lookup struct {
	q       string
	letters []int
	reply   bool // the reply quoting letter 0 answers it too
	mention bool // the family letter's paragraph answers it too
}

type topic struct {
	key     string
	letters [3]letter
	mention string    // one paragraph in a letter about several things
	about   [2]string // asked with no word the answers contain
	mixed   [2]string // one word the answers contain, the rest not
	exact   [2]lookup
}

var topics = []topic{
	{
		key: "car",
		letters: [3]letter{
			{"Harlow Garage", "service@harlow-garage.example", "Your Corolla is ready to collect",
				"Hello,\n\nThe Corolla passed its road test this morning. We fitted new front brake pads and rotors, topped up the coolant and rotated the tires. The noise you heard was a worn wheel bearing on the left side, so we replaced that as well.\n\nThe total comes to 412.60. We are open until six."},
			{"Harlow Garage", "service@harlow-garage.example", "Quote: timing belt and water pump",
				"Hello,\n\nWhile the engine was open our technician noticed that the timing belt is close to the end of its life. We suggest replacing it together with the water pump before the summer. Parts and labor would be 685.00, and we would need it for a day and a half."},
			{"Priya Nandakumar", "priya@nandakumar.example", "that rattle",
				"It is back! Same rattle from under the hood when I pull away from the lights, and the dashboard light came on again on the motorway. Can you ring the garage before they close?"},
		},
		mention: "The Corolla is back from the garage with new brake pads and it no longer squeals at every junction.",
		about:   [2]string{"automobile mechanic invoice", "vehicle repairs cost"},
		mixed:   [2]string{"garage vehicle repairs", "corolla mechanic invoice"},
		exact: [2]lookup{
			{q: "timing belt", letters: []int{1}},
			{q: "wheel bearing", letters: []int{0}, reply: true},
		},
	},
	{
		key: "dentist",
		letters: [3]letter{
			{"Bright Lane Practice", "frontdesk@brightlane.example", "Reminder: cleaning on the 14th at 9:20",
				"Dear patient,\n\nThis is a reminder of your cleaning with the hygienist on the 14th at 9:20. Please brush beforehand and arrive ten minutes early to update your form. To move it, call us at least one day ahead."},
			{"Bright Lane Practice", "frontdesk@brightlane.example", "Treatment plan: crown, upper left molar",
				"Dear patient,\n\nFollowing your X-ray, Dr. Osei recommends a crown on the upper left molar. The old filling has cracked and the enamel around it is thin. The work takes two visits, about two weeks apart."},
			{"Tomasz Wilk", "tomasz@wilk.example", "numb face",
				"I can't talk properly until about four, half my face is still numb. She drilled out the cavity and says the gum will be sore until the weekend. Soup tonight, please."},
		},
		mention: "Tomasz finally had the crown fitted on that molar and can chew on the left again.",
		about:   [2]string{"dentist appointment", "tooth pain dental surgery"},
		mixed:   [2]string{"molar tooth dental", "hygienist dentist appointment"},
		exact: [2]lookup{
			{q: "hygienist", letters: []int{0}, reply: true},
			{q: "subject:crown", letters: []int{1}},
		},
	},
	{
		key: "leak",
		letters: [3]letter{
			{"Ferris & Daughter", "jobs@ferris-daughter.example", "Visit booked: kitchen sink",
				"Hi,\n\nWe can come on Tuesday between eight and ten. Until then, please close the valve under the kitchen sink and put a bucket below the trap. The drip you describe sounds like a perished washer in the mixer tap, which takes twenty minutes."},
			{"Marguerite Dubois", "marguerite@dubois.example", "the ceiling downstairs",
				"There is a brown patch on the ceiling below the bathroom and it was wet to the touch this morning. I have turned the stopcock off. I think it is coming from the joint behind the shower tray."},
			{"Ferris & Daughter", "jobs@ferris-daughter.example", "Receipt for Tuesday",
				"Hi,\n\nThank you for your payment of 95.00. We replaced the washer in the mixer tap and resealed the joint behind the shower tray. The ceiling should dry within a fortnight. Wait until then before painting it."},
		},
		mention: "Our bathroom ceiling has finally dried after the business with the shower tray and the stopcock.",
		about:   [2]string{"plumber water leak", "plumbing pipe burst flood"},
		mixed:   [2]string{"bathroom plumbing leak", "ceiling flood damage pipe"},
		exact: [2]lookup{
			{q: "stopcock", letters: []int{1}, mention: true},
			{q: "perished washer", letters: []int{0}, reply: true},
		},
	},
	{
		key: "lisbon",
		letters: [3]letter{
			{"Azulejo Air", "bookings@azulejo-air.example", "Your booking ZK4QPT: Lisbon, 3 May",
				"Thank you for booking with Azulejo Air.\n\nReference ZK4QPT\nOutbound 3 May, 07:15, seat 14C\nReturn 10 May, 18:40, seat 15A\n\nOne cabin bag of up to 8 kg is included. Boarding closes 30 minutes before departure."},
			{"Casa do Mirante", "stay@casa-mirante.example", "Your room from 3 May to 10 May",
				"Dear guest,\n\nWe look forward to welcoming you to Lisbon. Your room has a balcony over the river and breakfast is served from seven. Check-in is from 15:00. The tram stops at our door, and the castle is a short climb away."},
			{"Ingrid Solberg", "ingrid@solberg.example", "what to see in Lisbon",
				"You must take the 28 tram early, before the crowds. Then the tile museum, custard tarts in Belem, and sunset from the castle walls. Bring shoes with grip, those cobbles are lethal in the rain."},
		},
		mention: "We are counting the days until Lisbon in May, and Ingrid has sent us a list of custard tarts to try.",
		about:   [2]string{"vacation flight hotel itinerary", "holiday trip abroad plans"},
		mixed:   [2]string{"lisbon hotel flight itinerary", "tram holiday trip"},
		exact: [2]lookup{
			{q: "ZK4QPT", letters: []int{0}, reply: true},
			{q: "from:casa-mirante.example", letters: []int{1}},
		},
	},
	{
		key: "mortgage",
		letters: [3]letter{
			{"Northgate Building Society", "lending@northgate-bs.example", "Your fixed rate ends on 30 June",
				"Dear customer,\n\nYour fixed rate of 2.14% ends on 30 June. After that date your monthly payment will move to our standard variable rate unless you choose a new deal. You can lock in a new rate up to three months ahead without an early repayment charge."},
			{"Owen Achterberg", "owen@achterberg-advice.example", "Remortgage options",
				"Morning,\n\nI compared eleven lenders. The best five-year remortgage is 3.89% with a 999 fee, and the best two-year one is 4.05% with none. With your remaining balance the five-year option is cheaper overall. I need payslips and three statements to apply."},
			{"Northgate Building Society", "lending@northgate-bs.example", "Valuation completed",
				"Dear customer,\n\nOur surveyor has valued the property at 318,000, which puts your loan-to-value at 61%. No further inspection is needed and your application now moves to underwriting."},
		},
		mention: "Owen has found us a cheaper remortgage deal, so the monthly payment will not jump after June after all.",
		about:   [2]string{"refinancing home debt", "house finance borrowing interest"},
		mixed:   [2]string{"remortgage refinancing house", "lenders borrowing interest"},
		exact: [2]lookup{
			{q: "remortgage", letters: []int{1}, mention: true},
			{q: "underwriting surveyor", letters: []int{2}},
		},
	},
	{
		key: "school",
		letters: [3]letter{
			{"Alder Primary", "office@alder-primary.example", "Year 4 assembly and spring concert",
				"Dear families,\n\nYear 4 will lead the assembly on Friday at 9:00 and you are warmly invited. The spring concert follows on the 21st in the main hall. Recorder players should bring a music stand."},
			{"Ms. Halloran", "halloran@alder-primary.example", "Leo's reading this term",
				"Hello,\n\nLeo has moved up two reading levels this term and helps others at his table. His spelling still trails behind. Ten minutes a night with the word list would make a real difference. I would like to meet after half-term to talk it through."},
			{"Alder Primary", "office@alder-primary.example", "Museum outing: consent form due Thursday",
				"Dear families,\n\nYear 4 visits the natural history museum on the 28th. Please sign the consent form by Thursday and send a packed lunch. We need two more adult helpers for the coach."},
		},
		mention: "Leo played the recorder in the Year 4 concert and only squeaked twice.",
		about:   [2]string{"teacher feedback son", "classroom education pupils"},
		mixed:   [2]string{"leo teacher feedback", "museum classroom pupils"},
		exact: [2]lookup{
			{q: "consent form", letters: []int{2}},
			{q: "from:halloran@alder-primary.example", letters: []int{1}},
		},
	},
	{
		key: "job",
		letters: [3]letter{
			{"Quillfeather Studio", "people@quillfeather.example", "Next step: a conversation with the design team",
				"Hello,\n\nThank you for sending your portfolio. The panel enjoyed it and would like to meet you by video for an hour on Wednesday. You will talk through one past project and do a short whiteboard exercise with two of our designers."},
			{"Quillfeather Studio", "people@quillfeather.example", "Senior designer: our offer",
				"Hello,\n\nWe are delighted to offer you the role of senior designer, starting on 1 September. The package includes 27 days of leave, a pension match and a yearly training budget. Please sign and return the attached contract by the 18th."},
			{"Bartholomew Finch", "bart@finch.example", "how did it go with the panel?",
				"So? Did they like the portfolio? I told Quillfeather you were the best designer I ever worked with, so if they ask for a reference I will say it again, louder."},
		},
		mention: "I start at Quillfeather on 1 September, so this is my last summer working from the kitchen table.",
		about:   [2]string{"job interview", "employment application hiring salary"},
		mixed:   [2]string{"quillfeather job interview", "designer employment salary"},
		exact: [2]lookup{
			{q: "whiteboard exercise", letters: []int{0}, reply: true},
			{q: `subject:"our offer"`, letters: []int{1}},
		},
	},
	{
		key: "dog",
		letters: [3]letter{
			{"Millbrook Clinic", "care@millbrook-clinic.example", "Biscuit is due for a booster",
				"Hello,\n\nOur records show that Biscuit's yearly booster is due this month, along with worming tablets. Labradors of this age also benefit from a quick weigh-in. Book online or call the front desk."},
			{"Millbrook Clinic", "care@millbrook-clinic.example", "Biscuit: lab results",
				"Hello,\n\nBiscuit's blood panel came back normal apart from slightly raised liver enzymes. That often follows a rich diet. Please cut out table scraps, stay with plain kibble for a month, and bring Biscuit back for a second sample."},
			{"Saoirse Keane", "saoirse@keane.example", "weekend with the hound",
				"Biscuit was an angel, apart from eating one sock. Two long walks a day, and slept across my feet every night. I found the leash in the hall after you left. The kibble ran out on Sunday, so I bought another sack."},
		},
		mention: "Biscuit has lost two kilos since the kibble regime began and has stopped stealing socks, mostly.",
		about:   [2]string{"veterinarian vaccination", "pet sitter puppy animal"},
		mixed:   [2]string{"biscuit veterinarian vaccination", "labradors pet animal"},
		exact: [2]lookup{
			{q: "liver enzymes", letters: []int{1}},
			{q: "worming tablets", letters: []int{0}, reply: true},
		},
	},
	{
		key: "tax",
		letters: [3]letter{
			{"Revenue Service", "no-reply@revenue.example", "File your return by 31 January",
				"You have not yet filed your self-assessment return. The deadline is 31 January. You will be charged a penalty of 100 if you file late, even if you owe nothing. Sign in to your account to begin."},
			{"Lindqvist Accounts", "greta@lindqvist-accounts.example", "Figures for your self-assessment",
				"Hi,\n\nI have entered your freelance earnings and the home office allowance. You can deduct the laptop and the train fares as well, if you kept the slips. On these numbers you owe 1,284.50. I will file once you approve."},
			{"Revenue Service", "no-reply@revenue.example", "We have received your return",
				"Thank you. Your self-assessment return was received on 22 January. Your reference is SA-7731-0940. Any refund is sent to the bank account on file within ten working days."},
		},
		mention: "Greta filed my self-assessment with nine days to spare, which is a personal record.",
		about:   [2]string{"income taxes", "fiscal bookkeeper declaration"},
		mixed:   [2]string{"freelance income taxes", "allowance fiscal declaration"},
		exact: [2]lookup{
			{q: "SA-7731-0940", letters: []int{2}},
			{q: "from:greta@lindqvist-accounts.example", letters: []int{1}},
		},
	},
	{
		key: "wedding",
		letters: [3]letter{
			{"Amara Okonjo", "amara@okonjo.example", "Save the date: Amara and Felix",
				"We are getting married! Please keep Saturday 12 September free. The ceremony is at the old mill at two, with dinner and dancing after. A proper invitation will follow, but tell us now if you can't eat something."},
			{"The Old Mill", "events@old-mill.example", "Seating plan and menu for 12 September",
				"Dear Amara and Felix,\n\nWe have you down for 84 guests at eleven round tables. Please send the final seating plan and menu choices three weeks ahead. The string quartet may set up from noon, and the cake can go in our cold store."},
			{"Felix Brandt", "felix@brandt.example", "speech panic",
				"Would you look over my speech? I thank her parents, tell the canoe story, and then I dry up. Also, the suit fitting is on Monday at five and I need someone honest there."},
		},
		mention: "Amara and Felix say their vows at the old mill in September, and I have been asked to read a poem.",
		about:   [2]string{"bride groom wedding", "marriage reception nuptials"},
		mixed:   [2]string{"amara wedding bride", "felix groom nuptials"},
		exact: [2]lookup{
			{q: "string quartet", letters: []int{1}},
			{q: `subject:"save the date"`, letters: []int{0}, reply: true},
		},
	},
	{
		key: "outage",
		letters: [3]letter{
			{"Pager", "alerts@pager.example", "[TRIGGERED] checkout-api: error rate 38%",
				"checkout-api is returning HTTP 503 for 38% of requests.\n\nRegion: eu-west\nStarted: 02:14 UTC\nOn call: Dmitri\nRunbook: restart the connection pool, then check replica lag."},
			{"Dmitri Vasquez", "dmitri@vasquez.example", "Postmortem draft: checkout-api",
				"Draft below. At 02:14 a schema migration locked the orders table. The connection pool filled up and checkout-api began to return 503s. I rolled back at 02:51. Action items: run migrations with a lock timeout, and alert on pool usage above 80%."},
			{"Pager", "alerts@pager.example", "[RESOLVED] checkout-api: error rate 0.1%",
				"checkout-api has recovered. Duration: 41 minutes. Acknowledged by Dmitri after 3 minutes."},
		},
		mention: "I was up half of Tuesday night because checkout-api fell over at 02:14, and Dmitri owes me a coffee.",
		about:   [2]string{"production outage incident", "server downtime crashed website"},
		mixed:   [2]string{"checkout-api outage incident", "dmitri server downtime"},
		exact: [2]lookup{
			{q: "replica lag", letters: []int{0}, reply: true},
			{q: "from:dmitri@vasquez.example postmortem", letters: []int{1}},
		},
	},
	{
		key: "parcel",
		letters: [3]letter{
			{"Swiftlark Courier", "tracking@swiftlark.example", "We missed you: parcel 9920418837",
				"We tried to bring parcel 9920418837 today at 11:42 but nobody was home. It is now at the depot on Canal Street. Bring photo ID, or choose another day online."},
			{"Tern & Thimble", "orders@tern-thimble.example", "Your lamp is on its way",
				"Good news! The brass desk lamp left our warehouse this afternoon with Swiftlark. It should reach you within three working days. The bulb is packed separately."},
			{"Yusuf Demir", "yusuf@demir.example", "box for you",
				"The courier left a box with me while you were out. It is heavy and says FRAGILE on every side. I am in until nine tonight, flat 6."},
		},
		mention: "The brass lamp went to the depot, then to Yusuf in flat 6, and at last to my desk.",
		about:   [2]string{"package delivery", "shipment shipping delivered neighbor"},
		mixed:   [2]string{"swiftlark package delivery", "lamp shipment delivered"},
		exact: [2]lookup{
			{q: "9920418837", letters: []int{0}, reply: true},
			{q: "brass desk lamp", letters: []int{1}, mention: true},
		},
	},
	{
		key: "gym",
		letters: [3]letter{
			{"Ironwood Club", "members@ironwood-club.example", "Your membership renews on 1 March",
				"Hi,\n\nYour Ironwood membership renews on 1 March at 34.00 a month. New this spring: spin at 6:30, a rebuilt squat rack area, and a sauna that works. To cancel, tell us 14 days ahead."},
			{"Coach Renata", "renata@ironwood-club.example", "Your next four weeks",
				"Four weeks, three sessions each. Squats and deadlifts on Monday, rowing on Wednesday, bench press and pull-ups on Friday. Add 2.5 kg when you finish every rep cleanly. Sleep counts as training."},
			{"Kofi Mensah", "kofi@mensah.example", "10k on Sunday",
				"Are you in for the 10k along the canal on Sunday? Slow pace, promise. My knee is fine again and I have new running shoes to break in. Pancakes after."},
		},
		mention: "Coach Renata has me doing deadlifts at dawn, and I can now carry both suitcases without complaint.",
		about:   [2]string{"fitness workout", "exercise jogging weightlifting"},
		mixed:   [2]string{"renata fitness workout", "squats exercise weightlifting"},
		exact: [2]lookup{
			{q: "deadlifts", letters: []int{1}, mention: true},
			{q: "sauna", letters: []int{0}, reply: true},
		},
	},
	{
		key: "garden",
		letters: [3]letter{
			{"Fennel & Finch", "hello@fennel-finch.example", "Your seed order has been packed",
				"Hello,\n\nPacked today: tomato Black Krim, runner bean Scarlet Emperor, and sweet pea Cupani. Sow the tomatoes indoors now. The beans can wait until the last frost has passed."},
			{"Beatrix Lund", "beatrix@lund.example", "slugs!!",
				"They ate every lettuce in one night. I have tried copper tape and beer traps. Do you still have that wool mulch? The roses need pruning as well, and I have lost my secateurs in the compost."},
			{"Allotment Committee", "secretary@plots.example", "Plot 17: hose ban and water butts",
				"Dear plot holder,\n\nFrom Monday no hoses may be used on site. Please fill cans from the water butts by the shed. The compost bay will be turned on Saturday, and wheelbarrows are welcome."},
		},
		mention: "The Black Krim tomatoes on plot 17 have gone wild, so everyone who visits leaves with a bag.",
		about:   [2]string{"gardening vegetables", "backyard planting flowers landscaping"},
		mixed:   [2]string{"tomatoes gardening vegetables", "roses backyard flowers"},
		exact: [2]lookup{
			{q: "scarlet emperor", letters: []int{0}, reply: true},
			{q: "secateurs", letters: []int{1}},
		},
	},
	{
		key: "flat",
		letters: [3]letter{
			{"Pemberton Lettings", "homes@pemberton-lettings.example", "Viewing: 2 bed flat, Orchard Road",
				"Hello,\n\nWe can show you the two-bedroom flat on Orchard Road on Thursday at 17:30. It is on the third floor with a lift, unfurnished, at 1,150 a month. The deposit is five weeks' rent and it is free from 1 August."},
			{"Pemberton Lettings", "homes@pemberton-lettings.example", "References and holding deposit",
				"Hello,\n\nThe landlord has accepted your offer for Orchard Road. To take it off the market we need a holding deposit of 265, proof of address, and a reference from your current landlord. The tenancy runs for twelve months."},
			{"Noor Haddad", "noor@haddad.example", "Orchard Road, my verdict",
				"I walked past. It faces south, there is a bakery opposite and the stairwell smells of paint, not damp. The second bedroom is tiny but would fit a cot. I say we go for it."},
		},
		mention: "We got the keys to the flat on Orchard Road, and Noor has already befriended the bakery opposite.",
		about:   [2]string{"apartment lease", "tenants real estate accommodation agent"},
		mixed:   [2]string{"orchard apartment lease", "landlord tenants agent"},
		exact: [2]lookup{
			{q: "holding deposit", letters: []int{1}},
			{q: "from:noor@haddad.example", letters: []int{2}},
		},
	},
	{
		key: "baby",
		letters: [3]letter{
			{"Hanne Vestergaard", "hanne@vestergaard.example", "She is here!",
				"Astrid arrived at 4:07 this morning, 3.4 kg, with a full head of black hair and strong opinions. Everyone is well and nobody has slept. Visitors from Sunday, and please bring lasagna."},
			{"Riverside Midwives", "team@riverside-midwives.example", "Your 28 week check",
				"Hello Hanne,\n\nYour 28 week check is on Monday at 10:15. We will measure your bump, take your blood pressure and listen to the heartbeat. Please bring your notes and a sample."},
			{"Joaquin Vestergaard", "joaquin@vestergaard.example", "hand-me-downs",
				"Does anyone still have a cot, a pram, or those tiny white vests? We have been given eleven stuffed giraffes and not one blanket. I can collect with the van on Saturday."},
		},
		mention: "Hanne and Joaquin brought little Astrid round, and she slept through lunch among the stuffed giraffes.",
		about:   [2]string{"newborn baby", "pregnancy childbirth infant"},
		mixed:   [2]string{"hanne pregnancy baby", "astrid newborn infant"},
		exact: [2]lookup{
			{q: "stuffed giraffes", letters: []int{2}, mention: true},
			{q: "from:riverside-midwives.example", letters: []int{1}},
		},
	},
	{
		key: "breach",
		letters: [3]letter{
			{"Lanternfish", "security@lanternfish.example", "Someone may have copied your details",
				"On 9 March an unauthorized person accessed a system holding names, email addresses and hashed passwords. Card numbers were not stored there. We have signed everybody out. Please choose a new password, and change it anywhere else you used it."},
			{"Lanternfish", "security@lanternfish.example", "New sign-in from a device we do not recognize",
				"Your account was opened from a new device at 03:22. If this was you, do nothing. If not, change your password now and turn on two-step verification."},
			{"Mirela Popescu", "mirela@popescu.example", "check your lanternfish account",
				"Did you get their note as well? I changed mine and turned on two-step verification. Mine was the same password I had on three other sites, so that was my evening."},
		},
		mention: "After the Lanternfish mess I changed forty-one passwords, and I recommend it to nobody.",
		about:   [2]string{"hacked data breach", "cybersecurity stolen credentials leak"},
		mixed:   [2]string{"lanternfish hacked breach", "unauthorized stolen credentials"},
		exact: [2]lookup{
			{q: "hashed passwords", letters: []int{0}, reply: true},
			{q: `subject:"device we do not recognize"`, letters: []int{1}},
		},
	},
	{
		key: "cooking",
		letters: [3]letter{
			{"Nonna Lucia", "lucia@bellandi.example", "the ragu, written down at last",
				"Brown the beef and the pork well, more than you think. Then onion, carrot and celery, slowly. A glass of red wine, let it go, then the tomatoes. Three hours on the smallest flame. Milk at the end. Never garlic."},
			{"Hugo Lindgren", "hugo@lindgren.example", "sourdough is alive",
				"Day six and the starter doubles in four hours. I baked a loaf last night: crisp crust, open crumb, slightly burnt underneath. I used 75% water and a cold rise in the fridge. Want some starter?"},
			{"Saffron Street Supper Club", "table@saffron-street.example", "Thursday: what to bring",
				"Eight of us on Thursday. Mei is braising short ribs with star anise. We still need a salad, something for a vegetarian, and a dessert that is not brownies. Tell us about nuts."},
		},
		mention: "I made Lucia's ragu for eleven people, and there was silence at the table for four full minutes.",
		about:   [2]string{"recipe ingredients", "homemade bread cookery instructions"},
		mixed:   [2]string{"ragu recipe ingredients", "sourdough homemade bread"},
		exact: [2]lookup{
			{q: "star anise", letters: []int{2}},
			{q: "starter crumb", letters: []int{1}},
		},
	},
	{
		key: "energy",
		letters: [3]letter{
			{"Windmere Power", "accounts@windmere-power.example", "Send us your meter reading",
				"We have estimated your use for two quarters. Send us a meter reading by the 25th so that you pay only for what you use. Your meter is usually near the front door. Note the black digits and ignore the red."},
			{"Windmere Power", "accounts@windmere-power.example", "Your tariff is changing",
				"From 1 April your unit price goes from 24.1p to 27.8p per kWh, and the standing charge from 41p to 53p a day. If you do nothing you stay on this tariff. You may leave without a fee until 31 March."},
			{"Solveig Aune", "solveig@aune.example", "panels on the roof?",
				"The installer says the roof can take ten panels facing south-west, about 3,900 kWh a year. With the battery it pays for itself in nine years. Shall we get a second opinion before the scaffolding goes up?"},
		},
		mention: "The panels are up on Solveig's roof, and the meter ran backwards for the whole of Sunday.",
		about:   [2]string{"electricity bill", "solar renewable utility"},
		mixed:   [2]string{"windmere electricity bill", "roof solar renewable"},
		exact: [2]lookup{
			{q: "standing charge", letters: []int{1}},
			{q: "scaffolding", letters: []int{2}},
		},
	},
	{
		key: "book",
		letters: [3]letter{
			{"Harbour Library", "loans@harbour-library.example", "Two loans are due back on Friday",
				"These loans are due back on Friday:\n\nThe Left Hand of Winter\nA Short History of Salt\n\nYou may renew each one twice, unless someone else has asked for it. Late items cost 20p a day."},
			{"Esther Goldwasser", "esther@goldwasser.example", "Tuesday group: next pick",
				"We are on for Tuesday at mine. We finish The Left Hand of Winter, so no spoilers before the last chapter please. Next month is Ravi's pick, and he threatens us with 900 pages of Russians."},
			{"Pagewright Press", "editors@pagewright.example", "Your manuscript",
				"Dear author,\n\nThank you for sending us the opening chapters. The voice is lively and the harbor scenes stay with you. The middle sags, though, and we would want the sister to appear sooner. We would gladly look at a revised draft."},
		},
		mention: "Our Tuesday group is stuck on page 300 of Ravi's Russians, and Esther has started serving wine.",
		about:   [2]string{"book club novel", "literature fiction publisher rejection"},
		mixed:   [2]string{"esther book novel", "manuscript publisher fiction"},
		exact: [2]lookup{
			{q: `"short history of salt"`, letters: []int{0}, reply: true},
			{q: "from:pagewright.example", letters: []int{2}},
		},
	},
	{
		key: "insurance",
		letters: [3]letter{
			{"Hollis Mutual", "claims@hollis-mutual.example", "Claim HM-55201: we need photographs",
				"Dear policyholder,\n\nWe have opened claim HM-55201 for the storm of 11 February. Please send photographs of the fallen fence and the broken greenhouse, with a builder's estimate. Your excess is 250."},
			{"Hollis Mutual", "claims@hollis-mutual.example", "Claim HM-55201: settled",
				"Dear policyholder,\n\nWe have settled claim HM-55201 for 1,730.00 after your excess. The money should arrive within five working days. Your premium at renewal may change."},
			{"Gareth Pugh", "gareth@pugh.example", "fence went down",
				"The wind took the whole fence last night, posts and all, and the greenhouse is in pieces across my lawn. Have you rung Hollis yet? My cousin can write the estimate."},
		},
		mention: "Hollis paid for the new fence in the end, though not for Gareth's garden gnomes.",
		about:   [2]string{"insurance compensation", "weather disaster reimbursement coverage"},
		mixed:   [2]string{"hollis insurance compensation", "greenhouse weather disaster"},
		exact: [2]lookup{
			{q: "HM-55201", letters: []int{0, 1}, reply: true},
			{q: "from:gareth@pugh.example fence", letters: []int{2}},
		},
	},
	{
		key: "grant",
		letters: [3]letter{
			{"Meridian Trust", "awards@meridian-trust.example", "Your proposal has been shortlisted",
				"Dear Dr. Amsel,\n\nYour proposal on kelp forests has reached our shortlist of twelve. Please send a two-page budget and letters from your partners by the 30th. The trustees meet in the first week of June."},
			{"Ottoline Amsel", "ottoline@amsel.example", "budget table, please check",
				"I have put two years of a field technician, the boat, and the lab fees in the budget. That leaves 6,000 for travel. The trustees dislike overheads above 15%, so I trimmed ours. Can you check my sums before Friday?"},
			{"Tidewater Journal", "desk@tidewater-journal.example", "Reviewer comments on your kelp manuscript",
				"Dear Dr. Amsel,\n\nBoth reviewers recommend minor revision. The first asks for a control site without urchins. The second wants the statistics redone with fewer assumptions. Please reply point by point within sixty days."},
		},
		mention: "Ottoline's kelp proposal is on the Meridian shortlist, so we may all be on that boat by autumn.",
		about:   [2]string{"research funding", "scientific academic marine biology money"},
		mixed:   [2]string{"kelp research funding", "trustees academic money"},
		exact: [2]lookup{
			{q: "urchins", letters: []int{2}},
			{q: "from:awards@meridian-trust.example", letters: []int{0}},
		},
	},
	{
		key: "choir",
		letters: [3]letter{
			{"Cantabile", "conductor@cantabile.example", "Thursday: Faure from bar 60",
				"Dear all,\n\nOn Thursday we take the Faure from bar 60. Altos, you are flat in the Sanctus, so please listen to the organ. Tenors, we can finally hear you. Black folders for the 19th."},
			{"Cantabile", "conductor@cantabile.example", "The 19th: arrive by 17:30",
				"Dear all,\n\nPlease be at St. Aldhelm's by 17:30 to warm up. Doors open at 19:00 and we begin at 19:30. We have sold 140 tickets. Stand by height, not by friendship."},
			{"Wilhelmina Roth", "mina@roth.example", "lost my voice",
				"I croak like a frog and can't manage the top A in the Sanctus. May I mouth it on Thursday and save myself for the 19th? Someone else should take the solo until then."},
		},
		mention: "The Faure at St. Aldhelm's sold out, and Mina got her top A back just in time.",
		about:   [2]string{"choir rehearsal", "singing vocal performance musicians"},
		mixed:   [2]string{"sanctus choir rehearsal", "faure singing performance"},
		exact: [2]lookup{
			{q: "aldhelm", letters: []int{1}, mention: true},
			{q: "altos tenors", letters: []int{0}, reply: true},
		},
	},
	{
		key: "printer",
		letters: [3]letter{
			{"Office Helpdesk", "helpdesk@corbel-works.example", "Ticket 30817: third floor, paper jam",
				"Ticket 30817 has been updated.\n\nThe fuser on the third floor machine is worn, which is why sheets jam and come out smudged. We have ordered the part. Until Wednesday, please send your jobs to the second floor."},
			{"Office Helpdesk", "helpdesk@corbel-works.example", "Ticket 30842: VPN drops every hour",
				"Ticket 30842 has been updated.\n\nYour VPN client is two versions behind and loses its session when the key rolls over. Please install the update from the software center, restart, and tell us whether it still drops."},
			{"Leopold Quist", "leopold@corbel-works.example", "it ate my slides",
				"The machine by the kitchen chewed up my slides ten minutes before the board meeting and now blinks amber at me. I have opened a ticket. Do you have any toner on your floor?"},
		},
		mention: "The third floor machine jams so often that Leopold has given it a name, and a birthday.",
		about:   [2]string{"broken printer", "computer technical problem troubleshooting"},
		mixed:   [2]string{"toner broken printer", "vpn computer troubleshooting"},
		exact: [2]lookup{
			{q: "ticket 30842", letters: []int{1}},
			{q: "fuser", letters: []int{0}, reply: true},
		},
	},
}
