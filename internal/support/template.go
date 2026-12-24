package support

import (
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"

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

// delayWords is a whole clause. It is "" when there is nothing to explain.
func (f facts) delayWords() string {
	if f.DelayReason == nil {
		return ""
	}
	status := orders.Status(f.order.Status)
	cooking := status == orders.Placed || status == orders.Accepted
	pick := func(goesOn bool, now, then string) string {
		if goesOn {
			return now
		}
		return then
	}
	switch *f.DelayReason {
	case PaymentPending:
		return pick(f.order.PaymentStatus == orders.PaymentPending && !status.Finished(),
			"we are still waiting for the payment to come through", "the payment took a while to come through")
	case RestaurantSlow:
		return pick(cooking, "the restaurant is taking longer than planned", "the restaurant took longer than planned")
	case NoRiderAvailable:
		if status == orders.Accepted {
			return "no rider has been assigned yet" // the search starts when the food is ready
		}
		return pick(f.order.RiderID == nil && !status.Finished(),
			"it is taking longer than usual to find a free rider", "it took longer than usual to find a free rider")
	case RidersNotResponding:
		return "the riders we asked first did not take the order"
	case RiderOffline:
		return "we have lost contact with the rider's phone"
	case RiderSlow:
		return pick(!status.Finished(), "the rider needs more time than planned", "the rider needed more time than planned")
	default:
		return pick(!status.Finished(), "everything is on time", "everything went on time")
	}
}

// spell rounds up, so that nobody waits longer than we said by our own rounding.
func spell(d time.Duration) string {
	n := max(1, int(math.Ceil(d.Minutes())))
	hours, rest := n/60, n%60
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

// startsSentence finds a placeholder at the start of a sentence, with what is before it.
var startsSentence = regexp.MustCompile(`(?:^|[.!?।\n])\s*\{\{[a-z_]+\}\}`)

// fill puts the facts into a text that check has passed.
func (f facts) fill(text string) string {
	words := strings.NewReplacer(
		statusPlaceholder, f.statusWords(), etaPlaceholder, f.etaWords(), delayPlaceholder, f.delayWords(),
	)
	text = startsSentence.ReplaceAllStringFunc(canonical(text), func(start string) string {
		before, _, _ := strings.Cut(start, "{{")
		filled := words.Replace(strings.TrimPrefix(start, before))
		if filled == "" {
			return before
		}
		return before + strings.ToUpper(filled[:1]) + filled[1:] // our own words, in ASCII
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
