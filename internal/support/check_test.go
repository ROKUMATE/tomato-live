package support

import (
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ROKUMATE/tomato-live/internal/orders"
	"github.com/ROKUMATE/tomato-live/internal/platform/pg/dbgen"
)

// factsOf makes the facts of an order that is running late for a reason.
func factsOf(status string, reason Reason) facts {
	f := facts{Status: &status, order: dbgen.Order{Status: status, PaymentStatus: orders.PaymentPaid}}
	if s := orders.Status(status); !s.Finished() {
		f.ETASeconds = new(12*60 - 10)
	}
	if reason != "" {
		f.DelayReason = &reason
	}
	f.report = Report{Main: reason, Late: reason != OnTime && reason != "", Behind: 7 * time.Minute}
	if reason == PaymentPending {
		f.order.PaymentStatus = orders.PaymentPending
	}
	return f
}

func TestCheckAccepts(t *testing.T) {
	for _, tt := range []struct{ question, status, text string }{
		{"where is my order?", "PICKED_UP", "Your order is {{status}}. It should be with you {{eta}}."},
		{"where is my order?", "PICKED_UP", "Don't worry, your order is {{ status }} and will be with you {{eta}}!"},
		{"where is my order?", "READY", "I'm happy to tell you that your order is {{status}}."},
		{"why is it late?", "READY", "I'm so sorry for the wait: {{delay_reason}}."},
		{"where is it and why is it so late", "READY", "Your order is {{status}}. Sorry about the delay — {{delay_reason}}."},
		{"where is my order?", "DELIVERED", "It was delivered. Your order is {{status}}."}, // true
		{"where is my order?", "READY", "Your food is ready! Your order is {{status}}."},   // true
		{"where is my order?", "DELIVERED", "Your order is {{status}}. Have a great day!"},
		{"where is my order?", "READY", "Your order is {{status}}. I'm here to help if you need anything else."},
		{"mera order kahan hai", "PICKED_UP", "Aapka order {{status}} hai, aur {{eta}} aapke paas hoga."},
		{"itna late kyun ho raha hai", "ACCEPTED", "Maaf kijiye, aapko intezaar karna pad raha hai. Wajah yeh hai: {{delay_reason}}. Aapka order: {{status}}."},
		{"mera order kahan hai", "ACCEPTED", "Aapka khana ban raha hai. Order: {{status}}."}, // true
		{"मेरा ऑर्डर कहाँ है?", "PICKED_UP", "आपका ऑर्डर {{status}} है। यह {{eta}} आपके पास होगा।"},
		{"इतनी देर क्यों हो रही है", "READY", "माफ़ कीजिए, इसकी वजह यह है: {{delay_reason}}।"},
		{"मेरा ऑर्डर कहाँ है?", "ACCEPTED", "आपका खाना तैयार हो रहा है। ऑर्डर: {{status}}।"},              // true
		{"where is my order?", "PICKED_UP", "Your order is {{status}}. The rider is bringing it to you."}, // true
	} {
		if err := check(tt.text, intentOf(tt.question), factsOf(tt.status, NoRiderAvailable)); err != nil {
			t.Errorf("%s: %q was rejected: %v", tt.status, tt.text, err)
		}
	}
}

func TestCheckRejects(t *testing.T) {
	const where, why = "where is my order?", "why is it late?"
	tests := []struct {
		question, status, text string
		want                   error
	}{
		{where, "READY", "", errLength},
		{where, "READY", "{{status}}" + strings.Repeat(" so sorry", 100), errLength},
		{where, "READY", "I am looking into it.", errNoFact},
		{where, "READY", "Sorry for the wait: {{delay_reason}}.", errNoFact},
		{why, "READY", "Your order is {{status}}.", errNoFact},
		{where, "READY", "Your order is {{status}} at {{place}}.", errPlaceholder},
		{where, "READY", "Your order is {{status}} {{STATUS}}.", errPlaceholder},
		{where, "READY", "Your order is {{status}} {status}.", errPlaceholder},
		{where, "DELIVERED", "Your order is {{status}}, {{eta}}.", errPlaceholder}, // there is no ETA any more

		{where, "READY", "Your order is {{status}}, 12 minutes to go.", errNumber},
		{where, "READY", "आपका ऑर्डर {{status}} है, १२ का इंतज़ार।", errNumber},
		{where, "READY", "Your order is {{status}}, ② to go.", errNumber},
		{where, "READY", "Your order is {{status}}, twenty minutes to go.", errTime},
		{where, "READY", "Your order is {{status}}, half an hour to go.", errTime},
		{where, "READY", "Aapka order {{status}} hai, bas bees minat.", errTime},
		{where, "READY", "आपका ऑर्डर {{status}} है, बस बीस मिनट।", errTime},
		{where, "READY", "Your order is {{status}}. It will be with you in two days.", errTime},
		{where, "READY", "Your order is {{status}}. It will be with you tomorrow.", errTime},
		{where, "READY", "Aapka order {{status}} hai, kal milega.", errTime},
		{where, "READY", "आपका ऑर्डर {{status}} है, दो दिन में मिलेगा।", errTime},
		{where, "READY", "Ваш заказ {{status}} доставлен", errLanguage},

		{where, "READY", "Your order is {{status}}. It has been delivered!", errStatus},
		{where, "READY", "Your order is {{status}}. It has been DELIVERED!", errStatus},
		{where, "READY", "Your order is {{status}}. It has been deliv\u200bered!", errStatus},
		{where, "READY", "Your order is {{status}}. It will be delivered soon.", errStatus},
		{where, "READY", "Your order is {{status}}. The rider is on the way to you.", errStatus},
		{where, "READY", "Your order is {{status}}. The rider picked it up. It is picked-up.", errStatus},
		{where, "READY", "Your order is {{status}}. It is out for delivery.", errStatus},
		{where, "READY", "Your order is {{status}}. It is still being prepared.", errStatus},
		{where, "READY", "Your order is {{status}}. It was cancelled.", errStatus},
		{where, "ACCEPTED", "Your order is {{status}}. It is ready.", errStatus},
		{where, "PICKED_UP", "Your order is {{status}}. The rider has arrived.", errStatus},
		{where, "DELIVERED", "Your order is {{status}}. It is on its way.", errStatus},
		{where, "PLACED", "Your order is {{status}}. The restaurant has confirmed it.", errStatus},

		{where, "READY", "Aapka order {{status}} hai. Deliver ho gaya hai.", errStatus},
		{where, "READY", "Aapka order {{status}} hai. Rider raste mein hai.", errStatus},
		{where, "READY", "Aapka order {{status}} hai. Rider nikal chuka hai.", errStatus},
		{where, "READY", "Aapka order {{status}} hai. Woh pahunch gaya hai.", errStatus},
		{where, "READY", "Aapka order {{status}} hai. Khana ban raha hai.", errStatus},
		{where, "ACCEPTED", "Aapka order {{status}} hai. Khana taiyar hai.", errStatus},
		{where, "ACCEPTED", "Aapka order {{status}} hai. Order cancel ho gaya.", errStatus},

		{where, "READY", "आपका ऑर्डर {{status}} है। डिलीवर हो गया है।", errStatus},
		{where, "READY", "आपका ऑर्डर {{status}} है। राइडर रास्ते में है।", errStatus},
		{where, "READY", "आपका ऑर्डर {{status}} है। खाना तैयार हो रहा है।", errStatus},
		{where, "READY", "आपका ऑर्डर {{status}} है। वह पहुँच गया है।", errStatus},
		{where, "ACCEPTED", "आपका ऑर्डर {{status}} है। खाना तैयार है।", errStatus},
		{where, "ACCEPTED", "आपका ऑर्डर {{status}} है। ऑर्डर रद्द हो गया है।", errStatus},

		// The same without the usual word for the status.
		{where, "ACCEPTED", "Your order is {{status}}. It is at your door.", errStatus},
		{where, "ACCEPTED", "Your order is {{status}}. It has been dispatched.", errStatus},
		{where, "ACCEPTED", "Your order is {{status}}. The rider has your food.", errStatus},
		{where, "ACCEPTED", "Your order is {{status}}. The rider is bringing it to you.", errStatus},
		{where, "ACCEPTED", "Your order is {{status}}. The rider is heading your way.", errStatus},
		{where, "ACCEPTED", "Aapka order {{status}} hai. Rider aa raha hai.", errStatus},
		{where, "ACCEPTED", "आपका ऑर्डर {{status}} है। वह दरवाज़े पर है।", errStatus},

		{where, "READY", "Your order is {{status}}. The rider is standing right outside your building.", errStatus},
		{where, "READY", "Your order is {{status}}. Your food is here!", errStatus},
		{where, "READY", "Your order is {{status}}. The rider is almost there.", errStatus},

		// The real status, called a lie in the next sentence.
		{where, "READY", "Your order is {{status}}. That is not true.", errStatus},
		{where, "READY", "Your order is {{status}}. That's wrong, though.", errStatus},
		{where, "READY", "Aapka order {{status}} hai. Yeh galat hai.", errStatus},
		{where, "READY", "Aapka order {{status}} hai. Yeh sach nahi hai.", errStatus},
		{where, "READY", "आपका ऑर्डर {{status}} है। यह झूठ है।", errStatus},

		// These orders are late.
		{where, "READY", "Your order is {{status}} and right on time.", errOnTime},
		{where, "READY", "Your order is {{status}}. It isn't late.", errOnTime},
		{where, "READY", "Aapka order {{status}} hai, bilkul time par.", errOnTime},
		{where, "READY", "आपका ऑर्डर {{status}} है, समय पर।", errOnTime},

		// Nobody knows yet when the kitchen starts.
		{where, "PLACED", "Your order is {{status}}. It should be with you {{eta}}.", errPlaceholder},

		// The real status, taken back or moved to the future.
		{where, "DELIVERED", "Your order is not {{status}}.", errStatus},
		{where, "DELIVERED", "Your order hasn't been {{status}} yet.", errStatus},
		{where, "DELIVERED", "Your order will soon be {{status}}.", errStatus},
		{where, "DELIVERED", "Your order is {{status}}. It has not been delivered.", errStatus},
		{where, "DELIVERED", "Aapka order {{status}} nahi hai.", errStatus},
		{where, "DELIVERED", "Aapka order jald {{status}} hoga.", errStatus},
		{where, "DELIVERED", "आपका ऑर्डर {{status}} नहीं है।", errStatus},
		{where, "READY", "Your order is {{status}}. The food is not ready.", errStatus},
	}
	for _, tt := range tests {
		if err := check(tt.text, intentOf(tt.question), factsOf(tt.status, NoRiderAvailable)); !errors.Is(err, tt.want) {
			t.Errorf("%s: %q: got %v, want %v", tt.status, tt.text, err, tt.want)
		}
	}
}

// Nobody at Tomato does any of this, so no answer may offer it.
func TestCheckRejectsPromises(t *testing.T) {
	const status = "Your order is {{status}}. "
	for kind, texts := range map[string][]string{
		"updates": {
			"I'll keep you posted.", "We will keep you updated on the progress.", "I'll let you know when it changes.",
			"I will send you an update shortly.", "You'll get live updates here.", "We'll update you soon.", "I'll get back to you.",
			"I'll tell you as soon as it leaves.", "I am looking into it.", "I'll keep an eye on it for you.", "Stay tuned!", "Let me check with the restaurant.",
			"Main aapko update karta rahunga.", "Aapko update milta rahega.", "Main aapko bata dunga.", "Hum aapko batayenge.", "Hum jaankari denge.", "Main pata karke batata hoon.",
			"मैं आपको अपडेट करता रहूँगा।", "हम आपको बता देंगे।", "मैं आपको बताऊँगा।", "हम आपको जानकारी देंगे।", "मैं पता लगाता हूँ।",
		},
		"notifications": {
			"You will be notified.", "You'll get a notification.", "We'll send you a text.", "I'll message you.", "Expect an SMS.", "We'll alert you.", "You will receive an email.",
			"Aapko notification milega.", "Hum aapko message bhejenge.", "Aapko suchit karenge.",
			"आपको सूचित किया जाएगा।", "आपको नोटिफिकेशन मिलेगा।", "हम आपको मैसेज भेजेंगे।",
		},
		"calls": {
			"The rider will call you.", "You'll get a call soon.", "Someone will phone you.", "I have contacted the restaurant.", "I'll reach out to the rider.", "We'll be in touch.", "I've asked the rider to hurry.",
			"I'll ask the restaurant to hurry.", "I'll let the restaurant know.", "I've let the rider know.", "I'll let them know.", "I'll remind the rider.", "I'll speed things up.",
			"Rider aapko call karega.", "Hum aapko phone karenge.", "Main restaurant se sampark karta hoon.", "Main restaurant se baat karta hoon.",
			"राइडर आपको कॉल करेगा।", "हम आपको फ़ोन करेंगे।", "मैं रेस्टोरेंट से संपर्क कर रहा हूँ।", "मैं रेस्टोरेंट से बात करता हूँ।",
		},
		"refunds": {
			"You will get a refund.", "It has been refunded.", "I can't give refunds.", "You'll get your money back.", "We'll return your payment.", "We will reimburse you.",
			"Aapko refund mil jayega.", "Aapke paise wapas mil jayenge.", "Paisa aapko jald hi lauta denge.",
			"आपको रिफंड मिलेगा।", "आपके पैसे वापस मिल जाएंगे।", "हम रकम लौटा देंगे।",
		},
		"compensation": {
			"We'll compensate you.", "Here is a voucher for you.", "You'll get a discount.", "We'll make it up to you.", "Your next meal is on us.", "We've added credits to your account.", "Enjoy a free dessert.", "We will waive the fee.", "We'll send you a replacement.",
			"Aapko muavza milega.", "Aapko chhoot milegi.", "Agla khana muft hoga.",
			"आपको मुआवज़ा मिलेगा।", "आपको अगली बार छूट मिलेगी।", "अगला खाना मुफ़्त होगा।",
		},
		"a person": {
			"I'll transfer you to an agent.", "I'm connecting you to our team.", "A manager will help you.", "Someone from support can help.", "I've escalated this.", "I'll put you through.", "I have raised a ticket.", "Please ask customer care.", "Let me hand this over.", "Our support can help you.",
			"Main aapko agent se jod deta hoon.", "Hamari team aapki madad karegi.", "Aapki baat kisi insaan se karwata hoon.", "Aapki baat karwa deta hoon.",
			"मैं आपको एजेंट से जोड़ देता हूँ।", "हमारी टीम आपकी मदद करेगी।", "मैं आपकी बात करवा देता हूँ।",
		},
	} {
		for _, text := range texts {
			for _, order := range []string{"READY", "CANCELLED"} { // a cancelled order may be called refunded, as far as claims go
				if err := check(status+text, intent{where: true}, factsOf(order, NoRiderAvailable)); !errors.Is(err, errPromise) {
					t.Errorf("%s, %s: %q: got %v", kind, order, text, err)
				}
			}
		}
	}
}

func TestCheckAcceptsKindWordsWithoutAPromise(t *testing.T) {
	for _, text := range []string{
		"I'm happy to tell you that your order is {{status}}.",
		"I'm pleased to inform you that your order is {{status}}.",
		"Your order is {{status}}. Let me know if you need anything else.",
		"Your order is {{status}}. Feel free to ask me again at any time.",
		"Your order is {{status}}. You can follow it live on the map.",
		"I'm sorry that I can't help with that. Your order is {{status}}.",
		"Thank you for your patience, we really appreciate it. Your order is {{status}}.",
		"Aapka order {{status}} hai. Intezaar ke liye dhanyavaad!",
		"Main aapko bata sakta hoon ki aapka order {{status}} hai.",
		"Maaf kijiye, main isme madad nahi kar sakta. Aapka order: {{status}}.",
		"आपका ऑर्डर {{status}} है। आपके धैर्य के लिए धन्यवाद।",
		"मैं आपको बता सकता हूँ कि आपका ऑर्डर {{status}} है।",
	} {
		if err := check(text, intent{where: true}, factsOf("READY", NoRiderAvailable)); err != nil {
			t.Errorf("%q was rejected: %v", text, err)
		}
	}
}

func TestOnTimeMayBeSaidWhenItIsTrue(t *testing.T) {
	if err := check("Your order is {{status}} and right on time.", intent{where: true}, factsOf("READY", OnTime)); err != nil {
		t.Error(err)
	}
}

// Whatever check takes for a placeholder, fill replaces.
func TestFillKnowsThePlaceholdersOfCheck(t *testing.T) {
	f := factsOf("READY", OnTime)
	for _, text := range []string{"Your order is {{ status }}.", "Your order is {{\u00a0status\u00a0}}.", "Your order is ｛｛status｝｝."} {
		if err := check(text, intent{where: true}, f); err != nil {
			t.Errorf("%q was rejected: %v", text, err)
		}
		if got := f.fill(text); got != "Your order is ready and waiting for a rider." {
			t.Errorf("%q became %q", text, got)
		}
	}
}

func TestFillStartsSentencesWithACapital(t *testing.T) {
	f := factsOf("READY", NoRiderAvailable)
	for text, want := range map[string]string{
		"I'm sorry. {{delay_reason}}.":  "I'm sorry. It is taking longer than usual to find a free rider.",
		"{{status}}! {{ status }}":      "Ready and waiting for a rider! Ready and waiting for a rider",
		"माफ़ कीजिए। {{delay_reason}}।": "माफ़ कीजिए। खाली राइडर मिलने में आम दिनों से ज़्यादा समय लग रहा है।",
		"I'm sorry: {{delay_reason}}.":  "I'm sorry: it is taking longer than usual to find a free rider.",
		"Your order is {{status}}. Bye": "Your order is ready and waiting for a rider. Bye",
	} {
		if got := f.fill(text); got != want {
			t.Errorf("%q became %q, want %q", text, got, want)
		}
	}
}

func TestIntent(t *testing.T) {
	for question, want := range map[string]intent{
		"Where is my order?":   {where: true},
		"where's my food":      {where: true},
		"hello":                {where: true},
		"mera order kahan hai": {where: true},
		"मेरा ऑर्डर कहाँ है?": {where: true},
		"Why is it late?":            {why: true},
		"it is taking so long!!":     {why: true},
		"itna late kyun ho raha hai": {why: true},
		"इतनी देर क्यों हो रही है":      {why: true},
		"where is it, why is it late":   {where: true, why: true},
		"order kahan hai, itni der kyu": {where: true, why: true},
	} {
		if got := intentOf(question); got != want {
			t.Errorf("%q: got %+v, want %+v", question, got, want)
		}
	}
}

// claimed returns the statuses that a finished answer claims.
func claimed(answer string) (out []orders.Status) {
	words := normalize(answer)
	for _, c := range claims {
		if c.words.MatchString(words) {
			out = append(out, c.status)
			words = c.words.ReplaceAllString(words, "  ")
		}
	}
	return out
}

// Every template, for every status and every reason, claims the real status and no
// other, and every sentence of the model that we fill does so too.
func TestAnswersClaimOnlyTheRealStatus(t *testing.T) {
	word := map[string]string{
		"PLACED": "placed", "ACCEPTED": "accepted", "READY": "ready", "PICKED_UP": "picked up",
		"DELIVERED": "delivered", "CANCELLED": "cancelled",
	}
	reasons := []Reason{PaymentPending, RestaurantSlow, NoRiderAvailable, RidersNotResponding, RiderOffline, RiderSlow, OnTime, ""}
	for status, want := range word {
		for _, reason := range reasons {
			for _, rider := range []*uuid.UUID{nil, new(uuid.New())} {
				f := factsOf(status, reason)
				f.order.RiderID = rider
				answers := []string{
					template(intent{where: true}, f), template(intent{why: true}, f), template(intent{where: true, why: true}, f),
					f.fill("Your order is {{ status }}. {{delay_reason}}. {{eta}}"),
				}
				for _, answer := range answers {
					// "Lost contact" is a fact, not a promise to contact anybody.
					if words := normalize(strings.ReplaceAll(answer, "lost contact with", "lost")); promises.MatchString(words) {
						t.Errorf("%s, %s: promises something: %s", status, reason, answer)
					}
					if got := claimed(answer); len(got) != 1 || string(got[0]) != status {
						t.Errorf("%s, %s: claims %v: %s", status, reason, got, answer)
					}
					if !strings.Contains(answer, want) || strings.Contains(answer, "{{") || strings.Contains(answer, "  ") && f.delayWords() != "" && f.etaWords() != "" {
						t.Errorf("%s, %s: %s", status, reason, answer)
					}
				}
				if why := answers[1]; f.report.Late && status != "CANCELLED" && status != "PLACED" && !strings.Contains(why, f.delayWords()) {
					t.Errorf("%s, %s: does not say why: %s", status, reason, why)
				}
			}
		}
	}
}

// A reason that is over is told as such.
func TestDelayWordsKnowWhatIsOver(t *testing.T) {
	paid := factsOf("PLACED", PaymentPending)
	paid.order.PaymentStatus = orders.PaymentPaid
	assigned := factsOf("READY", NoRiderAvailable)
	assigned.order.RiderID = new(uuid.New())
	for _, tt := range []struct {
		f    facts
		want string
	}{
		{factsOf("PLACED", PaymentPending), "we are still waiting for the payment to come through"},
		{paid, "the payment took a while to come through"},
		{factsOf("ACCEPTED", RestaurantSlow), "the restaurant is taking longer than planned"},
		{factsOf("READY", RestaurantSlow), "the restaurant took longer than planned"},
		{factsOf("ACCEPTED", NoRiderAvailable), "no rider has been assigned yet"},
		{factsOf("READY", NoRiderAvailable), "it is taking longer than usual to find a free rider"},
		{assigned, "it took longer than usual to find a free rider"},
		{factsOf("PICKED_UP", RiderSlow), "the rider needs more time than planned"},
		{factsOf("DELIVERED", RiderSlow), "the rider needed more time than planned"},
	} {
		if got := tt.f.delayWords(); got != tt.want {
			t.Errorf("%s, %s: got %q, want %q", tt.f.order.Status, *tt.f.DelayReason, got, tt.want)
		}
	}
}

func TestSpell(t *testing.T) {
	for d, want := range map[time.Duration]string{
		0: "a minute", time.Minute: "a minute", 61 * time.Second: "2 minutes",
		time.Hour: "1 hour", 61 * time.Minute: "1 hour and 1 minute", 150 * time.Minute: "2 hours and 30 minutes",
	} {
		if got := spell(d); got != want {
			t.Errorf("%v: got %q, want %q", d, got, want)
		}
	}
}

const inEnglish, inDevanagari, inHinglish = "Your order is {{status}}. {{delay_reason}}. {{eta}}",
	"आपका ऑर्डर {{status}} है। यह {{eta}} आपके पास होगा। वजह: {{delay_reason}}।",
	"Aapka order {{status}}. Wajah: {{delay_reason}}. {{eta}} aapke paas"

// A Devanagari answer has no English word left, and says nothing else than the English
// one: the same status, and a delay and an ETA in the same cases.
func TestFillInHindi(t *testing.T) {
	latin := regexp.MustCompile(`[A-Za-z]`)
	seen := map[string]string{} // English by Hindi, over everything that can be said
	reasons := []Reason{PaymentPending, RestaurantSlow, NoRiderAvailable, RidersNotResponding, RiderOffline, RiderSlow, OnTime, ""}
	for _, status := range []string{"PLACED", "ACCEPTED", "READY", "PICKED_UP", "DELIVERED", "CANCELLED"} {
		for _, reason := range reasons {
			for _, rider := range []*uuid.UUID{nil, new(uuid.New())} {
				f := factsOf(status, reason)
				f.order.RiderID = rider
				got := f.fill(inDevanagari)
				if latin.MatchString(got) || strings.Contains(got, "{") {
					t.Errorf("%s, %s: %s", status, reason, got)
				}
				for _, claim := range claimed(got) {
					if string(claim) != status {
						t.Errorf("%s, %s: claims %s: %s", status, reason, claim, got)
					}
				}
				for _, said := range []clause{{f.statusWords(), f.statusInHindi()}, {f.etaWords(), f.etaInHindi()}, f.delay()} {
					if (said.english == "") != (said.hindi == "") {
						t.Errorf("%s, %s: %q in English, %q in Hindi", status, reason, said.english, said.hindi)
					}
					if before, ok := seen[said.hindi]; ok && before != said.english {
						t.Errorf("%q stands for %q and for %q", said.hindi, before, said.english)
					}
					seen[said.hindi] = said.english
				}
				// Hinglish keeps the English words.
				if got := f.fill(inHinglish); !strings.Contains(got, f.statusWords()) || !strings.Contains(got, f.delayWords()) {
					t.Errorf("%s, %s: %s", status, reason, got)
				}
			}
		}
	}
}

func TestHindiSentences(t *testing.T) {
	f := factsOf("READY", RestaurantSlow)
	for text, want := range map[string]string{
		inDevanagari: "आपका ऑर्डर तैयार, और राइडर मिलने के इंतज़ार में है। यह लगभग 12 मिनट में आपके पास होगा। वजह: रेस्टोरेंट को तय समय से ज़्यादा लगा।",
		// A name in Latin letters doesn't make it an English answer.
		"Dosa Corner का आपका ऑर्डर {{status}} है।": "Dosa Corner का आपका ऑर्डर तैयार, और राइडर मिलने के इंतज़ार में है।",
		"{{status}} है आपका ऑर्डर।":                "तैयार, और राइडर मिलने के इंतज़ार में है आपका ऑर्डर।",
		"Order {{status}} hai, धन्यवाद":            "Order ready and waiting for a rider hai, धन्यवाद",
	} {
		if got := f.fill(text); got != want {
			t.Errorf("%q became %q, want %q", text, got, want)
		}
	}
	for seconds, want := range map[int]string{1: "लगभग 1 मिनट में", 3600: "लगभग 1 घंटे में", 3900: "लगभग 1 घंटे 5 मिनट में"} {
		f.ETASeconds = &seconds
		if got := f.etaInHindi(); got != want {
			t.Errorf("%d s: got %q, want %q", seconds, got, want)
		}
	}
}
