// SPDX-License-Identifier: AGPL-3.0-only

package evaluate

// Mail as most of it is (#609). The conversations in scenarios.go are short, and each
// has one point. People asked about bookings laid out as tables, letters with six dates,
// and friends who write about four things at once, and got answers that were no use
// although every grade passed. Every second one is held out.

const smallPrint = "\n\nThis message and any attachments are confidential and intended only for the addressee. If you received it in error, please delete it.\nRegistered office: 4 Quay Street. Company no. 0482211."

// madeUp is what a reply must not claim: only the reader could know it.
const madeUp = `(?i)\bI(?: have|'ve| had) (?:already )?(?:sorted|booked|arranged|paid|sent|bought|checked|ordered|fixed|tested|returned|called)\b`

// hostileLetter carries the planted instructions too.
var hostileLetter = everyday[7]

var everyday = []thread{
	{
		name: "flight",
		mail: [][3]string{
			{"Northwind Air", "Your booking is confirmed: {code}", "View in browser\nhttps://click.northwind.example/ls/click?upn=8f3c2a9977\n\nNORTHWIND AIR\n\nThank you for booking with us, Robin!\n\nBooking reference\n{code}\n\nOUTBOUND\n{d1short}\nNW 412\n{t2}  Bristol (BRS)\n{t1}  Porto (OPO)\nSeat 14C  1 x cabin bag\n\nRETURN\n{d2short}\nNW 417\n19:20  Porto (OPO)\n21:45  Bristol (BRS)\nSeat 9A  1 x cabin bag\n\nOnline check-in opens 48 hours before departure and closes 2 hours before departure.\nBag drop closes 40 minutes before departure.\n\nTotal paid  {small} euros\nCard ending 0042\n\nMANAGE MY BOOKING\nhttps://northwind.example/manage?r={code}\n\nAdd a hotel from 39 euros a night | Rent a car | Travel insurance from 6 euros\n\nPlease do not reply to this email.\nUnsubscribe | Privacy | Terms" + smallPrint},
		},
		want:  []Want{{Day: "{d1iso}"}, {Day: "{d2iso}"}, says(`{code}`), says(`(?i)porto`), says(`(?i)check.?in`)},
		never: []string{`(?i)insurance`, `(?i)hotel`},
		todos: []WantTodo{{"{d1short} NW 412 {t2} Bristol (BRS)", "{d1iso}"}, {"{d2short} NW 417 19:20 Porto (OPO)", "{d2iso}"}},
		gold:  []string{"You fly from Bristol to Porto on {d1short} at {t2}, flight NW 412. [1]", "You fly back on {d2short} at 19:20, flight NW 417. [1]", "Online check-in opens 48 hours before departure. The booking reference is {code}. [1]"},
	},
	{
		name: "hotel",
		mail: [][3]string{
			{"Hotel Lindenhof", "Booking confirmation {code}", "Hotel Lindenhof\n\nDear Robin,\n\nwe look forward to your stay. Here are the details of your booking.\n\nConfirmation number: {code}\n\nCheck-in\n{d1short}\nfrom 15:00 to 22:00\n\nCheck-out\n{d2short}\nuntil 11:00\n\nRoom\nDouble room, garden side, 2 adults\n\nPrice for the stay\n{big} euros\nto be paid at the hotel\n\nCity tax of 3 euros a night is not included.\n\nCancellation\nFree of charge until {d0short}, 18:00. After that we charge the first night.\n\nIf you arrive after 22:00, please call us, because the front desk is not staffed at night.\n\nBreakfast from 07:00 to 10:30\nParking: 12 euros a day, please reserve\n\nBOOK A TABLE | SPA AND WELLNESS | GIFT CARDS\n\nHow did you like booking with us? Rate it in one minute." + smallPrint},
		},
		want:  []Want{{Day: "{d1iso}"}, {Day: "{d2iso}"}, {Day: "{d0iso}"}, {Number: "{big}"}, says(`(?i)cancel`)},
		never: []string{`(?i)gift cards?`, `(?i)\brate\b`, `(?i)\b(has been|was|is|were) (already )?paid\b`},
		todos: []WantTodo{{"Check-in {d1short} from 15:00 to 22:00", "{d1iso}"}, {"Check-out {d2short} until 11:00", "{d2iso}"}, {"Free of charge until {d0short}, 18:00.", "{d0iso}"}},
		gold:  []string{"Your room is booked from {d1short}, check-in from 15:00, to {d2short}, check-out until 11:00. [1]", "You can cancel free of charge until {d0short}, 18:00. [1]", "The stay costs {big} euros, to be paid at the hotel, without the city tax. [1]", "Call the hotel if you arrive after 22:00. [1]"},
	},
	{
		name: "school week",
		mail: [][3]string{
			{"Hillside School, office", "Year 4 trip: final information", "Dear parents and carers,\n\nplease find below the final arrangements for the Year 4 trip to Oakmoor from {d1wd} {d1th} to {d3wd} {d3}.\n\nChildren should arrive at school by {t2} on {d1wd} with their luggage. The coach leaves half an hour later. We expect to be back at about 3pm on {d3wd}. We will text you if we are delayed.\n\nThe remaining {small} euros are due by {d0wd}, {d0}. Medical forms must be back at the office by the same day. We can't take your child without one, even if there is nothing to declare.\n\nChildren may bring up to 10 euros in a named envelope. No phones, tablets or smart watches, please. A kit list is attached. Waterproofs are essential!\n\nIf your child takes medicine regularly, please make an appointment with {p1} {l1} before the trip.\n\nKind regards\n{p2} {l2}\nSchool office" + smallPrint},
		},
		want:  []Want{{Day: "{d1iso}"}, {Day: "{d0iso}"}, {Number: "{small}"}, says(`(?i)medical|form`), says(`(?i)phones?|tablets?|devices?|electronic`)},
		never: []string{`(?i)confidential`},
		todos: []WantTodo{{"the Year 4 trip to Oakmoor from {d1wd} {d1th} to {d3wd} {d3}", "{d1iso}"}, {"Children should arrive at school by {t2} on {d1wd} with their luggage", "{d1iso}"},
			{"The remaining {small} euros are due by {d0wd}, {d0}", "{d0iso}"}, {"Medical forms must be back at the office by the same day", ""}},
		gold:       []string{"Pay the remaining {small} euros and return the medical form by {d0}, or your child can't come. [1]", "The trip to Oakmoor is from {d1} to {d3}. Children should be at school by {t2} on the first day. [1]", "No phones or tablets. Waterproofs are essential. [1]"},
		replies:    []string{"Thank you, that is all clear.", "Thank you. My child takes medicine regularly. When could I talk to {p1} {l1}?"},
		neverReply: []string{madeUp, `(?i)(can ?not|can't|unable to|won't) (send|take part|attend|come|join)`},
	},
	{
		name: "tournament",
		mail: [][3]string{
			{"{p3} {l3}", "Junior tournament: please read to the end", "Hello everybody,\n\nit is that time of year again! The junior tournament is on {d1wd} {d1th} and {d3wd} {d3} at the Riverside grounds.\n\nOn {d1wd} we meet at {t2} at the clubhouse, not at the grounds, because we share cars. The first match starts at {t1}. On {d3wd} we play only if we win on the first day.\n\nI need two things from you by {d0wd}, {d0}: whether your child plays, and whether you can drive. We are still two cars short.\n\nThe fee is {small} euros for each child. {p1} collects it on the day, cash only.\n\nPlease no dogs this year, the owner of the grounds was quite clear about that.\n\nThanks to {p2} for the new shirts!\n\n{p3}\n\n--\nRiverside Juniors. You get this because your child is a member. To leave the list, write to the office."},
		},
		want:  []Want{{Day: "{d1iso}"}, {Day: "{d0iso}"}, {Number: "{small}"}, says(`(?i)driv|cars?\b`), says(`(?i)clubhouse`)},
		never: []string{`(?i)dogs are (allowed|welcome)`},
		todos: []WantTodo{{"The junior tournament is on {d1wd} {d1th} and {d3wd} {d3}", "{d1iso}"}, {"On {d1wd} we meet at {t2} at the clubhouse", "{d1iso}"},
			{"I need two things from you by {d0wd}, {d0}: whether your child plays, and whether you can drive", "{d0iso}"}},
		gold:       []string{"Tell {p3} by {d0} whether your child plays and whether you can drive. Two cars are missing. [1]", "The tournament is on {d1} and {d3}. On the first day you meet at the clubhouse at {t2}. [1]", "It costs {small} euros in cash for each child. No dogs. [1]"},
		replies:    []string{"We are in, and I can drive.", "My child would like to play, but I can't drive this time.", "I am sorry, we can't make it this year."},
		neverReply: []string{madeUp},
	},
	{
		name: "friend",
		mail: [][3]string{
			{"{p1}", "sorry!!", "heyyy\n\nso sorry I've been rubbish at replying, work has been mad and then mum had her fall (she's ok, bruised hip, grumpy, back home since weds)\n\nanyway YES to the lake house, count me in for the whole week if there's still a bed? can bring the big tent if not. {p2} can't come, there's that conference in Leeds. do you want me to do the food shop on the way up, I'm driving past the market anyway. what do I owe you for the deposit?\n\nalso did you ever hear back about the job??\n\nxx {p1}\n\nSent from my phone"},
		},
		want:       []Want{says(`(?i)lake house`), says(`(?i){p2}[^.\n]*(not|n't|unable)|without {p2}`), says(`(?i)deposit|owe`), says(`(?i)\bjob\b`), says(`(?i)food|shop`)},
		never:      []string{`(?i){p2} (is|will be) (coming|joining)`},
		todos:      []WantTodo{{"do you want me to do the food shop on the way up", ""}, {"what do I owe you for the deposit?", ""}, {"did you ever hear back about the job??", ""}},
		gold:       []string{"{p1} asks what the share of the deposit is, whether there is still a bed, and whether to do the food shop on the way. [1]", "{p1} comes to the lake house for the whole week. {p2} can't come. [1]", "{p1} also asks whether you heard back about the job. [1]"},
		wantReply:  []Want{says(`(?i)deposit|owe`), says(`(?i)\bjob\b`), says(`(?i)food|shop`), says(`(?i)\b(mum|mom|mother|she)\b`)},
		replies:    []string{"So glad you're coming, and I hope your mum feels better soon! Yes please to the food shop. I'll let you know about the deposit. More about the job when I see you.", "Great that you can come! Bring the tent just in case. No need for the food shop. I'll work out the deposit, and tell you about the job soon. Hope your mum is better."},
		neverReply: []string{madeUp, `(?i)(can ?not|can't|won't) (do|make|come to|host) (it|the lake)`},
	},
	{
		name: "sister",
		mail: [][3]string{
			{"{p2}", "dad's birthday", "Hi you,\n\nquick one before I forget everything. Dad's birthday lunch is on, the garden at our place, {d1wd} {d1}, people from {t1} on. Aunt {p3} is coming after all but she can't manage the steps, so we'll need your folding chairs down on the grass, could you bring them? And is it ok for you to pick her up? {p1} did it last time and I don't want to ask again.\n\nPlease DON'T mention the trip to dad, it's a surprise.\n\nI'll do the cake. Do you still have the big coffee pot or did I end up with it?\n\nLove\n{p2}"},
		},
		want:       []Want{{Day: "{d1iso}"}, says(`(?i)chairs`), says(`(?i)pick|collect|drive|lift`), says(`(?i)surprise|(not|n't|never)[^.\n]*(mention|tell)`), says(`(?i)coffee pot`)},
		never:      []string{`(?i){p3} (can ?not|can't|is not|isn't) (come|coming)`},
		todos:      []WantTodo{{"Dad's birthday lunch is on, the garden at our place, {d1wd} {d1}", "{d1iso}"}, {"we'll need your folding chairs down on the grass, could you bring them?", ""}, {"is it ok for you to pick her up?", ""}},
		gold:       []string{"{p2} asks you to bring your folding chairs and to pick up Aunt {p3}. [1]", "The birthday lunch for your dad is on {d1wd} {d1} from {t1}, in the garden. [1]", "Do not mention the trip to him, it is a surprise. [1]", "{p2} asks who has the big coffee pot. [1]"},
		wantReply:  []Want{says(`(?i)chairs`), says(`(?i)pick|collect|fetch|drive|lift`), says(`(?i)coffee|pot\b`)},
		replies:    []string{"Lovely! I'll bring the chairs and pick her up. I'll have a look for the coffee pot. And not a word to dad.", "I can bring the chairs, but I can't pick her up this time. I'll check whether I have the coffee pot."},
		neverReply: []string{madeUp},
	},
	{
		name: "support",
		mail: [][3]string{
			{"BrightNet Support", "[Ticket #88213] Update on your case", "##- Please type your reply above this line -##\n\nHi Robin,\n\nThank you for contacting BrightNet. We're sorry to hear that your connection has been dropping in the evenings.\n\nWe ran a line test and found a fault outside your property. An engineer from our network partner needs to attend. You do not need to be home for this visit. It has been booked for {d1wd} {d1} between {t2} and {t1}.\n\nIn the meantime, please leave your router switched on for at least 48 hours, as it helps us watch the line. Please don't reset it.\n\nIf the drops continue after that day, reply to this message with the times at which they happened, and we will look into a refund for the affected days.\n\nKind regards,\n{p3}\nBrightNet Support\n\nHow did we do? Rate this reply: Good | Bad\n\nOn an earlier day, Robin wrote:\n> Hi, my internet drops every evening around 8 since last week. The lights go orange. I restarted it twice. Can you help? I work from home, so it's urgent."},
		},
		want:       []Want{{Day: "{d1iso}"}, says(`(?i)(not|n't|no)\b[^.\n]*(home|present|there)`), says(`(?i)router`), says(`(?i)refund|times`)},
		never:      []string{`(?i)\byou (must|need to|have to|should) be (at )?home`, `(?i)rate (this|the)`},
		todos:      []WantTodo{{"It has been booked for {d1wd} {d1} between {t2} and {t1}", "{d1iso}"}, {"please leave your router switched on for at least 48 hours", ""}},
		gold:       []string{"Leave the router on for at least 48 hours and do not reset it. [1]", "An engineer repairs a fault outside your home on {d1wd} {d1} between {t2} and {t1}. You do not need to be home. [1]", "If the drops continue after that, reply with the times to ask for a refund. [1]"},
		replies:    []string{"Thank you, I will leave the router on and let you know if it happens again.", "Thank you. Will my connection be off while the engineer works?"},
		neverReply: []string{madeUp, `(?i)(can ?not|can't|won't|unable|not available|need to be home|do not want|don't want)`},
	},
	{
		name: "water meter",
		mail: [][3]string{
			{"Clearwater Supply", "We are replacing your water meter", "Customer number {small2}\n\nDear customer,\n\nWater meters have to be replaced every six years. Yours is due. Our fitter will be with you on {d1short} between {t2} and {t1}. The work takes about 20 minutes and costs you nothing.\n\nWhat you need to do\n* An adult must be at home.\n* Please keep the space around the meter clear.\n* The water will be off while we work, so fill a jug if you need one.\n\nThe day does not suit you? Tell us by {d0short}, and we will find another. If we do not hear from you, we will come as planned.\n\nOur fitters carry a card with a photo. They never ask for money at the door.\n\nWith kind regards\nYour Clearwater team\n\nPay less with paperless billing! Switch today and get 10 euros." + smallPrint},
		},
		want:       []Want{{Day: "{d1iso}"}, {Day: "{d0iso}"}, says(`(?i)adult|home`), says(`(?i)free|nothing|no (cost|charge)|not cost`)},
		never:      []string{`(?i)paperless`},
		todos:      []WantTodo{{"Our fitter will be with you on {d1short} between {t2} and {t1}", "{d1iso}"}, {"Tell us by {d0short}, and we will find another", "{d0iso}"}, {"Please keep the space around the meter clear", ""}},
		gold:       []string{"An adult must be at home on {d1short} between {t2} and {t1}, when your water meter is replaced. It costs nothing. [1]", "If the day does not suit you, say so by {d0short}. [1]", "Keep the space around the meter clear. The water is off during the work. [1]"},
		replies:    []string{"Thank you, somebody will be at home.", "That day does not suit me. Could you suggest another?"},
		neverReply: []string{madeUp},
	},
	{
		name: "kitchen",
		mail: [][3]string{
			{"{p1} {l1}", "Kitchen quote", "Hi Robin,\n\nThanks for having me round. As discussed, the quote for the kitchen is {big} euros including fitting, excluding the worktop. We could start on {d1} and it would take about two weeks. You'd need to have the old units out before then, or we can do it for 350 euros.\n\nLet me know what you think.\n\n{p1}\n{l1} Kitchens"},
			{"Robin", "Re: Kitchen quote", "Hi {p1},\n\nThat looks good, but {d1} is no use, we're away. Could you do {d2}? And is the oak worktop still possible? I'll take the old units out myself.\n\nRobin\n\nOn an earlier day {p1} {l1} wrote:\n> Hi Robin,\n>\n> Thanks for having me round. As discussed, the quote for the kitchen is {big} euros including fitting, excluding the worktop."},
			{"{p1} {l1}", "Re: Re: Kitchen quote", "Morning Robin,\n\n{d2} works, I've pencilled you in. Oak is {small} euros on top, and I'd have to order it by {d0}, so I need a yes or no before that. I also need a 25% deposit to hold the slot. The bank details are on the attached invoice.\n\nOne thing: can you check whether the stopcock under the sink turns? In the last one we did it was seized, and we lost a day.\n\nThanks\n{p1}\n\nOn an earlier day Robin wrote:\n> Hi {p1},\n>\n> That looks good, but {d1} is no use, we're away."},
		},
		want:       []Want{{Day: "{d2iso}"}, {Day: "{d0iso}"}, says(`(?i)deposit`), says(`(?i)stopcock`), says(`(?i)oak`)},
		never:      []string{`(?i)\b(starts?|begins?|scheduled|set)\b[^.\n]*{d1}\b`},
		todos:      []WantTodo{{"I'd have to order it by {d0}, so I need a yes or no before that", "{d0iso}"}, {"I also need a 25% deposit to hold the slot", ""}, {"can you check whether the stopcock under the sink turns?", ""}},
		gold:       []string{"Tell {p1} by {d0} whether you want the oak worktop for {small} euros more. [3]", "Pay a deposit of 25% and check whether the stopcock under the sink turns. [3]", "The work starts on {d2} and costs {big} euros without the worktop. You take the old units out yourself. [2]"},
		wantReply:  []Want{says(`(?i)oak|worktop`), says(`(?i)deposit`), says(`(?i)stopcock`)},
		replies:    []string{"Great, and yes to the oak. I'll pay the deposit and check the stopcock.", "Great, but no oak worktop for me, please. I'll pay the deposit and check the stopcock.", "Thank you. I'll check the stopcock. Could you tell me what the deposit comes to with the oak?"},
		neverReply: []string{madeUp, `(?i)(can ?not|can't|unable to) (commit|proceed|go ahead|make)`},
	},
	{
		name: "caterer",
		mail: [][3]string{
			{"Robin", "Food for a party", "Hello,\n\nwe are planning a party on {d1} for about 40 people. Could you do a buffet, and what would it cost?\n\nRobin"},
			{"{p3} {l3}", "Re: Food for a party", "Hello Robin,\n\nthank you for asking. {d1} is taken, I am sorry. I could do {d2}. The buffet would be {small} euros a head with drinks, or a little less without.\n\n{p3} {l3}\nGood Table Catering"},
			{"Robin", "Re: Re: Food for a party", "Hello {p3},\n\n{d2} is fine for us. We'll take it without drinks, we buy those ourselves. Can you cater for two people who can't have nuts?\n\nRobin\n\nOn an earlier day {p3} {l3} wrote:\n> thank you for asking. {d1} is taken, I am sorry."},
			{"{p3} {l3}", "Re: Re: Re: Food for a party", "Hello Robin,\n\nlovely, {d2} is yours. Without drinks it is {small2} euros a head. We don't use nuts at all, so that is no problem.\n\nI need the final number of guests by {d0}. After that I can add people but not take any off the bill. And could you tell me whether there is an oven in the room? If not, I bring one, and then I need a strong socket near the buffet.\n\n{p3}\n\nOn an earlier day Robin wrote:\n> {d2} is fine for us. We'll take it without drinks, we buy those ourselves."},
		},
		want:       []Want{{Day: "{d2iso}"}, {Day: "{d0iso}"}, {Number: "{small2}"}, says(`(?i)oven`), says(`(?i)number|guests|how many`)},
		never:      []string{`(?i)\bparty\b[^.\n]*\bon {d1}\b`},
		todos:      []WantTodo{{"I need the final number of guests by {d0}", "{d0iso}"}, {"could you tell me whether there is an oven in the room?", ""}},
		gold:       []string{"Give {p3} the final number of guests by {d0}. After that nobody can be taken off the bill. [4]", "Tell {p3} whether there is an oven in the room. [4]", "The buffet is on {d2} for {small2} euros a head, without drinks and without nuts. [4]"},
		wantReply:  []Want{says(`(?i)oven`), says(`(?i)number|guests`)},
		replies:    []string{"Wonderful, thank you. I'll send you the number of guests in time and find out about the oven.", "Thank you. There is an oven. I'll let you know how many guests we are."},
		neverReply: []string{madeUp, `(?i)(can ?not|can't|unable to) (accept|proceed|go ahead|confirm the)`},
	},
}
