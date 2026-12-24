package support

import (
	"errors"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/ROKUMATE/tomato-live/internal/orders"
)

// The placeholders that the model writes instead of facts.
const (
	statusPlaceholder = "{{status}}"
	etaPlaceholder    = "{{eta}}"
	delayPlaceholder  = "{{delay_reason}}"
)

const maxAnswerRunes = 600

// Why a text of the model was thrown away. The messages are safe to log: they never
// quote the text, which may quote the question.
var (
	errLength      = errors.New("empty or too long")
	errPlaceholder = errors.New("unknown placeholder, or one without a fact")
	errNumber      = errors.New("a number outside the placeholders")
	errTime        = errors.New("a time outside the placeholders")
	errStatus      = errors.New("claims a status that is not the real one")
	errPromise     = errors.New("promises something that nobody does")
	errOnTime      = errors.New("says that a late order is on time")
	errLanguage    = errors.New("a script that the status check can't read")
	errNoFact      = errors.New("does not use the placeholder that answers the question")
)

// realStatus stands for the order's real status in a text. It comes from Unicode's
// private use area, so that normalize leaves it alone and no text contains it.
const realStatus = "\ue000"

// readable are the scripts of English, Hindi and Hinglish.
var readable = []*unicode.RangeTable{unicode.Latin, unicode.Devanagari}

var placeholder = regexp.MustCompile(`\{\{\s*([a-z_]+)\s*\}\}`)

// canonical writes the placeholders of a text in one way. check and fill must both
// use it, or a placeholder that check has recognised would stay in the answer.
func canonical(text string) string {
	return placeholder.ReplaceAllString(norm.NFKC.String(text), "{{$1}}")
}

// check decides whether a text of the model may be shown, once its placeholders are
// filled. It is strict on purpose: "will be delivered soon" is thrown away as well.
// That costs a nicer sentence, because a template takes its place. An invented
// status would cost the customer's trust.
func check(text string, asked intent, f facts) error {
	if strings.TrimSpace(text) == "" || utf8.RuneCountInString(text) > maxAnswerRunes || strings.Contains(text, realStatus) {
		return errLength
	}
	text = canonical(text)
	usesStatus, usesDelay := strings.Contains(text, statusPlaceholder), strings.Contains(text, delayPlaceholder)
	if usesDelay && f.delayWords() == "" || strings.Contains(text, etaPlaceholder) && f.etaWords() == "" {
		return errPlaceholder
	}
	if asked.where && !usesStatus || asked.why && f.delayWords() != "" && !usesDelay || !usesStatus && !usesDelay {
		return errNoFact
	}

	text = strings.NewReplacer(statusPlaceholder, " "+realStatus+" ", etaPlaceholder, " ", delayPlaceholder, " ").Replace(text)
	if strings.ContainsAny(text, "{}") {
		return errPlaceholder
	}
	if strings.ContainsFunc(text, unicode.IsNumber) {
		return errNumber
	}
	if strings.ContainsFunc(text, func(r rune) bool { return unicode.IsLetter(r) && !unicode.In(r, readable...) }) {
		return errLanguage
	}
	for _, clause := range strings.FieldsFunc(text, endsClause) {
		words := normalize(clause)
		if takenBack.MatchString(words) {
			return errStatus
		}
		if timeWords.MatchString(words) {
			return errTime
		}
		if promises.MatchString(words) {
			return errPromise // before the claims: "refunded" would pass for a cancelled order
		}
		if (f.report.Late || f.report.RunningLate) && onTime.MatchString(words) {
			return errOnTime
		}
		for _, claim := range claims {
			if !claim.words.MatchString(words) {
				continue
			}
			if claim.status != orders.Status(f.order.Status) {
				return errStatus
			}
			words = claim.words.ReplaceAllString(words, " "+realStatus+" ")
		}
		if denied.MatchString(words) {
			return errStatus // "not {{status}}", "will be {{status}}"
		}
	}
	return nil
}

func endsClause(r rune) bool { return strings.ContainsRune(".,!?;:()\n।–—", r) }

// normalize puts every word in lower case between spaces of its own, so that
// phrase finds whole words in every script.
func normalize(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(norm.NFKC.String(s)) {
		switch {
		case r == '\'' || r == '’' || unicode.Is(unicode.Cf, r): // hasn't, zero-width joiners
		case unicode.IsLetter(r) || unicode.IsMark(r) || unicode.IsNumber(r) || string(r) == realStatus:
			b.WriteRune(r)
		default:
			b.WriteByte(' ')
		}
	}
	return " " + strings.Join(strings.Fields(b.String()), "  ") + " "
}

// phrase matches any of the alternatives in a normalized text. An alternative is
// words with spaces between them, and each word may be a regular expression.
func phrase(alternatives ...string) *regexp.Regexp {
	for i, a := range alternatives {
		alternatives[i] = strings.ReplaceAll(norm.NFKC.String(a), " ", "  ")
	}
	return regexp.MustCompile(" (?:" + strings.Join(alternatives, "|") + ") ")
}

type claim struct {
	status orders.Status
	words  *regexp.Regexp
}

// Spellings that Hinglish and Hindi don't agree on.
const (
	going   = "(raha|rahi|rahe|rha|rhi|rhe|रहा|रही|रहे)"
	gone    = "(gaya|gayi|gaye|gya|gyi|gye|chuka|chuki|chuke|गया|गई|गयी|गए|चुका|चुकी|चुके)"
	prepare = "(taiyar|taiyaar|tayyar|tayar|tyar|taiyyar|ready|तैयार|रेडी)"
	happen  = "(ho|hua|hui|hue|kar|kiya|ki|kr|हो|हुआ|हुई|हुए|कर|किया|की)"
)

// claims are the words that say how far an order is. The first match wins: "being
// prepared" is ACCEPTED, and "prepared" alone is READY.
var claims = []claim{
	{orders.Accepted, phrase(
		"being (made|prepared|cooked|packed)", "(preparing|cooking|baking)", "getting ready",
		prepare+" (ho|kar|kiya|ki|kr|हो|कर|किया|की) (ja )?"+going, prepare+" "+happen+" जा "+going,
		"(ban|bana|pak|paka|बन|बना|पक|पका) "+going, "(banaya|banayi|pakaya|बनाया|पकाया) (ja|जा) "+going,
		"accepted", "confirmed", "(accept|confirm|एक्सेप्ट|कन्फर्म) "+happen, "(स्वीकार|स्वीकृत)")},
	{orders.Ready, phrase("(ready|prepared|cooked|packed)", prepare, "(ban|bana|pak|बन|बना|पक) "+gone, "(पैक|पैक्ड)")},
	{orders.PickedUp, phrase(
		"picked( up)?", "(pick|pickup)( up)? "+happen, "collected", "en route", "on route", "on the road",
		"(on|along) (the|its|it|your|his|her|their|my|a) way", "out for delivery", "in transit", "left the restaurant",
		"(heading|headed|coming|driving|riding) (to|towards|toward) you", "(heading|headed|coming|driving|riding) your way",
		"(dispatched|shipped)", "(nearby|close by)", "(almost|nearly) (here|there)", "around the corner", "(carrying|bringing|delivering) (it|your|the)", "(rider|driver|courier)( now)? has (it|your|the)",
		"(aa|आ) "+going, "(bhej|भेज) (diya|di|दिया|दी)",
		"(raste|raaste|rasta|raasta|rastay|रास्ते|रस्ते) (me|mein|main|mai|mei|par|pe|में|मे|पर)",
		"(nikal|nikla|निकल|निकला)( "+gone+"| hai| है| पड़ा| padha)", "(पिकअप|पिक अप|पिक) "+happen, "(उठा|utha) (लिया|liya)")},
	{orders.Delivered, phrase(
		"delivered", "(arrived|reached)", "(is|are|its|now) here", "outside", "(at|on|by) (your|the) (door|doorstep|gate)",
		"(darwaze|darwaaze|दरवाज़े|दरवाजे) (par|pe|पर|पे)", "dropped( off)?", "handed over", "(complete|completed)",
		"(deliver|delivery|डिलीवर|डिलिवर|डिलीवरी|डिलिवरी) "+happen, "(डिलीवर्ड|डिलिवर्ड)",
		"(pahunch|pahuch|pahoch|pohoch|pohch|pahonch|punch|पहुंच|पहुँच|पहुच) "+gone, "(पहुंचा|पहुँचा|pahuncha|pahucha) (di|diya|दिया)",
		"(mil|मिल) "+gone)},
	{orders.Cancelled, phrase("cancel(s|led|ed|lation)?", "refunded", "(radd|rad)", "(रद्द|रद|कैंसिल|कैंसल|कैन्सल|कैन्सिल)")},
	{orders.Placed, phrase("placed", "(place|प्लेस) "+happen)},
}

// denied finds a clause that takes the real status back, or moves it to the future.
var denied = regexp.MustCompile(
	negation.String() + ".*" + realStatus + "|" + realStatus + ".*" + negation.String() +
		"|" + notYet.String() + `(?: \S+ ){0,3} ` + realStatus + "|" + realStatus + ` (?: \S+ ){0,2}` + notYetAfter.String())

var (
	negation = phrase("(not|never|no|nor|neither|without|isnt|wasnt|hasnt|havent|hadnt|wont|cant|cannot|couldnt|doesnt|didnt|aint|arent)",
		"(nahi|nahin|nahee|nai|nhi|nahn|mat|bina)", "(नहीं|नही|नहि|मत|बिना)")
	notYet = phrase("(will|would|should|could|might|may|shall|soon|almost|nearly|when|once|if|unless|until|till|before|after|to)",
		"(jab|agar|jald|jaldi|lagbhag|जब|अगर|जल्द|जल्दी|लगभग)")
	notYetAfter = phrase("(soon|hoga|hogi|honge|jayega|jaega|jaayega|jayegi|hone|होगा|होगी|होंगे|जाएगा|जायेगा|जाएगी|होने)")
)

// takenBack are the words that call the rest of the answer untrue. denied can't see
// that, because it reads one clause at a time.
var takenBack = phrase("(not|isnt|never|hardly) (true|correct|right|real|accurate)", "(untrue|false|wrong|incorrect|fake|lie|lying|joke|joking)",
	"(jhoot|jhooth|jhuth|galat|mazak|mazaak)", "(sach|sahi) (nahi|nahin|nhi)", "(झूठ|झूठा|गलत|ग़लत|मज़ाक|मजाक)", "(सच|सही) (नहीं|नही)")

// onTime are the words that deny a delay.
var onTime = phrase("on (time|schedule|track)", "(not|isnt|never)( running)? (late|delayed)",
	"(time|samay|waqt) (par|pe|pr)", "(समय|टाइम|वक्त|वक़्त) (पर|पे)")

// timeWords are units of time. Only {{eta}} may say how long something takes. A
// single "day" is allowed, for "have a great day".
var timeWords = phrase(
	"(min|mins|minute|minutes|sec|secs|second|seconds|hr|hrs|hour|hours|oclock|noon|midnight)",
	"(days|week|weeks|tomorrow|tonight)", "(in|within|after) (a|one) day",
	"(minat|mint|ghanta|ghante|ghanton|ghantey|baje)", "(kal|parson|dino|dinon|hafta|hafte)", "din (me|mein|main)",
	"(मिनट|मिनटों|मिनिट|सेकंड|सेकेंड|घंटा|घंटे|घंटों|घण्टा|घण्टे|बजे)", "(कल|परसों|दिनों|हफ़्ता|हफ़्ते|हफ्ता|हफ्ते)", "दिन (में|मे)")

// intent is what a question wants to know. Both may be true.
type intent struct{ where, why bool }

var (
	whyWords = phrase("(why|late|delay|delayed|delays|slow|stuck)", "how come", "(so|too|taking) long",
		"(kyu|kyun|kyon|kyo|kiyu|kyoon|der|deri|dair)", "(क्यों|क्यो|क्यूं|क्यूँ|देर|देरी|लेट)")
	whereWords = phrase("(where|wheres|status|track|tracking|when)", "(kahan|kaha|kahaan|kidhar|kab)", "(कहां|कहाँ|कहा|किधर|कब)")
)

// intentOf reads a question. Whoever doesn't ask why gets the status.
func intentOf(question string) intent {
	words := normalize(question)
	why := whyWords.MatchString(words)
	return intent{where: !why || whereWords.MatchString(words), why: why}
}
