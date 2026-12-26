package support

import (
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/ROKUMATE/tomato-live/internal/orders"
)

// statusWords says the status in plain words that contain it. It continues "Your
// order is".
func (f facts) statusWords() string {
	switch orders.Status(f.order.Status) {
	case orders.Placed:
		if f.order.PaymentStatus == orders.PaymentPending {
			return "placed and waiting for the payment"
		}
		return "placed and waiting for the restaurant to accept it"
	case orders.Accepted:
		return "accepted and being prepared"
	case orders.Ready:
		if f.order.RiderID != nil {
			return "ready, and a rider is coming to collect it"
		}
		return "ready and waiting for a rider"
	case orders.PickedUp:
		return "picked up and on the way"
	case orders.Delivered:
		return "delivered"
	default:
		return "cancelled"
	}
}

// etaWords continues "should be with you". It is "" when nothing is on its way, and
// while nobody can say when the kitchen starts, because the order isn't paid or
// accepted yet.
func (f facts) etaWords() string {
	status := orders.Status(f.order.Status)
	if f.ETASeconds == nil || status == orders.Placed || status.Finished() {
		return ""
	}
	return "in about " + spell(time.Duration(*f.ETASeconds)*time.Second)
}

// clause says one thing in both languages.
type clause struct{ english, hindi string }

// delayWords is a whole clause. It is "" when there is nothing to explain.
func (f facts) delayWords() string { return f.delay().english }

func (f facts) delay() clause {
	if f.DelayReason == nil {
		return clause{}
	}
	status := orders.Status(f.order.Status)
	cooking := status == orders.Placed || status == orders.Accepted
	pick := func(goesOn bool, now, then clause) clause {
		if goesOn {
			return now
		}
		return then
	}
	switch *f.DelayReason {
	case PaymentPending:
		return pick(f.order.PaymentStatus == orders.PaymentPending && !status.Finished(),
			clause{"we are still waiting for the payment to come through", "भुगतान अभी तक पूरा नहीं हुआ है"},
			clause{"the payment took a while to come through", "भुगतान पूरा होने में कुछ समय लगा"})
	case RestaurantSlow:
		return pick(cooking,
			clause{"the restaurant is taking longer than planned", "रेस्टोरेंट को तय समय से ज़्यादा लग रहा है"},
			clause{"the restaurant took longer than planned", "रेस्टोरेंट को तय समय से ज़्यादा लगा"})
	case NoRiderAvailable:
		if status == orders.Accepted { // the search starts when the food is ready
			return clause{"no rider has been assigned yet", "अभी कोई राइडर तय नहीं हुआ है"}
		}
		return pick(f.order.RiderID == nil && !status.Finished(),
			clause{"it is taking longer than usual to find a free rider", "खाली राइडर मिलने में आम दिनों से ज़्यादा समय लग रहा है"},
			clause{"it took longer than usual to find a free rider", "खाली राइडर मिलने में आम दिनों से ज़्यादा समय लगा"})
	case RidersNotResponding:
		return clause{"the riders we asked first did not take the order", "जिन राइडरों से पहले पूछा गया, उन्होंने ऑर्डर नहीं लिया"}
	case RiderOffline:
		return clause{"we have lost contact with the rider's phone", "राइडर के फ़ोन से हमारा संपर्क टूट गया है"}
	case RiderSlow:
		return pick(!status.Finished(),
			clause{"the rider needs more time than planned", "राइडर को तय समय से ज़्यादा लग रहा है"},
			clause{"the rider needed more time than planned", "राइडर को तय समय से ज़्यादा लगा"})
	default:
		return pick(!status.Finished(),
			clause{"everything is on time", "सब कुछ समय पर चल रहा है"}, clause{"everything went on time", "सब कुछ समय पर हुआ"})
	}
}

// wholeTime rounds up, so that nobody waits longer than we said by our own rounding.
func wholeTime(d time.Duration) (hours, minutes int) {
	n := max(1, int(math.Ceil(d.Minutes())))
	return n / 60, n % 60
}

// spell says a time in words that follow "in about".
func spell(d time.Duration) string {
	hours, rest := wholeTime(d)
	switch {
	case hours == 0 && rest == 1:
		return "a minute"
	case hours == 0:
		return plural(rest, "minute")
	case rest == 0:
		return plural(hours, "hour")
	default:
		return plural(hours, "hour") + " and " + plural(rest, "minute")
	}
}

// inHindi reports whether most letters of a text are Devanagari. The placeholders don't
// count. Hinglish has Latin letters, so it keeps the English words.
func inHindi(text string) bool {
	hindi, latin := 0, 0
	for _, r := range placeholder.ReplaceAllString(text, "") {
		switch {
		case unicode.Is(unicode.Devanagari, r):
			hindi++
		case unicode.Is(unicode.Latin, r):
			latin++
		}
	}
	return hindi > latin
}

// statusInHindi stands before "है", or after a colon.
func (f facts) statusInHindi() string {
	switch orders.Status(f.order.Status) {
	case orders.Placed:
		if f.order.PaymentStatus == orders.PaymentPending {
			return "भुगतान के इंतज़ार में"
		}
		return "रेस्टोरेंट की मंज़ूरी के इंतज़ार में"
	case orders.Accepted:
		return "मंज़ूर और रसोई में"
	case orders.Ready:
		if f.order.RiderID != nil {
			return "तैयार, और उसे लेने निकले राइडर के इंतज़ार में"
		}
		return "तैयार, और राइडर मिलने के इंतज़ार में"
	case orders.PickedUp:
		return "राइडर के पास और रास्ते में"
	case orders.Delivered:
		return "डिलीवर हो चुका"
	default:
		return "रद्द हो चुका"
	}
}

func (f facts) etaInHindi() string {
	if f.etaWords() == "" {
		return ""
	}
	hours, minutes := wholeTime(time.Duration(*f.ETASeconds) * time.Second)
	switch {
	case hours == 0:
		return fmt.Sprintf("लगभग %d मिनट में", minutes)
	case minutes == 0:
		return fmt.Sprintf("लगभग %d घंटे में", hours)
	default:
		return fmt.Sprintf("लगभग %d घंटे %d मिनट में", hours, minutes)
	}
}

// startsSentence finds a placeholder at the start of a sentence, with what is before it.
var startsSentence = regexp.MustCompile(`(?:^|[.!?।\n])\s*\{\{[a-z_]+\}\}`)

// fill puts the facts into a text that check has passed.
func (f facts) fill(text string) string {
	status, eta, delay := f.statusWords(), f.etaWords(), f.delayWords()
	if inHindi(text) {
		status, eta, delay = f.statusInHindi(), f.etaInHindi(), f.delay().hindi
	}
	words := strings.NewReplacer(statusPlaceholder, status, etaPlaceholder, eta, delayPlaceholder, delay)
	text = startsSentence.ReplaceAllStringFunc(canonical(text), func(start string) string {
		before, _, _ := strings.Cut(start, "{{")
		filled := words.Replace(strings.TrimPrefix(start, before))
		if filled == "" {
			return before
		}
		first, size := utf8.DecodeRuneInString(filled)
		return before + string(unicode.ToUpper(first)) + filled[size:] // Devanagari has no capitals
	})
	return strings.TrimSpace(words.Replace(text))
}

const noOrderAnswer = "I couldn't find an order of yours yet. Once you have placed one, ask me here and I'll tell you where it is."

// template answers from the facts alone, for whenever there is no text of the model
// that we may show.
func template(asked intent, f facts) string {
	status := orders.Status(f.order.Status)
	delayed := f.report.Late || f.report.RunningLate
	first := "Your order is " + f.statusWords() + "."
	eta := f.etaWords()

	switch status {
	case orders.Cancelled:
		answer := "I'm sorry, your order was cancelled, so it won't be coming."
		if f.order.PaymentStatus == orders.RefundDue {
			answer += " Our records show that you had already paid for it." // nobody pays it back yet, so we don't say so
		}
		return answer
	case orders.Delivered:
		first = "Your order has been delivered."
		switch {
		case f.report.Late:
			first += fmt.Sprintf(" I'm sorry it came about %s late: %s.", spell(f.report.Behind), f.delayWords())
		case asked.why:
			first += " It came on time."
		default:
			first += " Enjoy your meal!"
		}
		return first
	case orders.Placed:
		if f.order.PaymentStatus == orders.PaymentPending {
			return first + " As soon as the payment comes through, the restaurant can start on it."
		}
		return first + " You can ask me again at any time."
	}

	if !delayed {
		if eta != "" {
			first = strings.TrimSuffix(first, ".") + ", and it should be with you " + eta + "."
		}
		if asked.why {
			first += " The good news is that it is still on time."
		}
		return first
	}
	how := "is running late"
	if f.report.Late {
		how = "is late"
	}
	first += fmt.Sprintf(" I'm sorry that it %s: %s.", how, f.delayWords())
	if eta != "" {
		first += " It should be with you " + eta + "."
	}
	return first
}
