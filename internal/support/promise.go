package support

// promises are the words that offer something nobody here does: to send updates or
// notifications, to call, to pay money back or make up for a delay, or to hand the
// customer to a person. An order moves on by itself, and this answer is all that
// support does.
//
// Like the rest of check they look at words, not at meaning. "I can't give refunds"
// is thrown away as well, and a template answers instead.
var promises = phrase(
	// Updates. "I'm happy to tell you" and "let me know" stay allowed.
	"updates", "(keep|keeping|kept) (\\S+ ){0,2}(posted|updated|informed|in the loop)", "(keep|keeping) (an|my|our) eye",
	"(will|ill|well|shall|let me|lemme|going to|gonna|(i|we) (can|could)) (\\S+ ){0,2}(update|inform|check|follow)",
	"(send|sending|give|giving|share|sharing|provide|providing|post|posting|get|receive) (\\S+ ){0,3}update",
	"(inform|informed|informing|tell|told|telling|ask|asked|asking|remind|reminded|reminding) (the|your) (rider|driver|courier|restaurant|kitchen)",
	"(let|letting) (the|your) (rider|driver|courier|restaurant|kitchen) know", "(let|letting) (them|him|her) know",
	"(speed|speeding) (\\S+ ){0,3}up", "(expedite|expedited|expediting|prioritise|prioritize|prioritised|prioritized)",
	"(another|an|next|further|more) update (soon|shortly|later|when|once|as)", "(update|updating|updated) (you|u)",
	"(let|letting) (you|u) know", "(tell|telling|inform|informing) (you|u) (when|once|as soon|the moment|if|about any)",
	"(tell|telling) (you|u) more", "(stay|stand|standing) (tuned|by)", "(get|getting|come|coming) back to (you|u)",
	"follow(ing)? up", "(look|looking) into", "monitor(ing)?",
	// Notifications.
	"(notify|notifies|notified|notifying|notification|notifications)", "(alert|alerts|alerted|alerting)",
	"(text|texting|message|messaging|email|emailing|mail|sms|ping|pinging|whatsapp|buzz) (you|u)",
	"(a|an|the|by|via|through|send|sending|get|receive) (\\S+ )?(text|message|email|mail|sms|whatsapp)",
	// Calls, and any other contact.
	"(call|calls|called|calling|callback)", "(phone|phoning|ring|ringing) (you|u|the|them|him|her)", "(by|over the|on the) phone",
	"(contact|contacts|contacted|contacting)", "reach(ed|ing)? out", "(be|get|getting|keep|stay|put|putting) in touch",
	"(check|checking|checked|speak|speaking|spoke|spoken|talk|talking|talked) (with|to) (the|your|our|my|them|him|her|a|an)",
	// Money back, and anything to make up for it.
	"(refund|refunds|refunded|refunding|refundable|reimburse|reimbursed|reimbursement|chargeback)",
	"(money|payment|amount|cash) (\\S+ ){0,2}back", "(return|returning|pay|paying|give|giving) (\\S+ ){0,3}(money|payment|amount)",
	"(compensate|compensated|compensating|compensation|compensations)", "(make|making|made) (it|this|that) up",
	"(voucher|vouchers|coupon|coupons|credit|credits|credited|discount|discounts|discounted|cashback|goodwill|gift|waive|waived|waiving)",
	"(free|complimentary) (\\S+ )?(meal|delivery|order|food|dessert|item|dish|of)", "on (us|the house)", "for free",
	"(replacement|replacements|resend|redeliver|remake)",
	// A person.
	"(human|humans|agent|agents|representative|representatives|rep|manager|managers|supervisor|supervisors|executive|specialist|advisor|adviser|colleague|colleagues|teammate|helpline|hotline)",
	"(team|staff)", "(real|live|actual|another) person", "someone (from|will|else|who|to|at|on|can)", "customer (care|service|support)", "support (can|could|will)",
	"(transfer|transfers|transferred|transferring|escalate|escalated|escalating|escalation)",
	"(connect|connecting|connected) (you|u)", "(put|putting|pass|passing|hand|handing) (you|u) (\\S+ )?(through|over|on|to)",
	"(pass|passed|passing|forward|forwarded|forwarding) (this|that|it|your \\S+) (\\S+ )?(on|over|along|to)",
	"(hand|handing) (this|that|your \\S+) (\\S+ )?(over|to)",
	"(ticket|tickets|complaint|complaints)",

	// The same in Hinglish.
	"(update|updates|apdet) "+latinDo, "(inform|suchit|soochit) "+latinDo, "(khabar|soochna|suchna|jaankari|jankari|sandesh) (\\S+ )?"+latinDo,
	"bata (du|dun|dunga|dungi|doon|doonga|doongi|denge|dega|degi)", "bata(du|dun|dunga|dungi|doon|doonga|doongi|denge|dega|degi)",
	"(bataunga|bataungi|bataoonga|bataenge|batayenge|bataayenge|bataega|batayega|batayegi|batate rahenge|batata rahunga|batati rahungi)",
	"(phone|fone|phon|message|sms|email) (\\S+ )?"+latinDo, "sampark", "(baat|bat) (kar|kara|karwa|karva)\\S*", "(pata|check) (kar|karke|karta|karti|laga)\\S*",
	"(paisa|paise|paisay|paison|rupaye|rupay|rupaya|rakam|raashi) (\\S+ ){0,3}(wapas|vapas|waapas|wapis|vapis|laut\\S*)",
	"(wapas|vapas|waapas|wapis|vapis) (\\S+ )?(kar|mil|de|di|dila|dilwa|aa|ho)\\S*",
	"(muawza|muavza|muaavza|muaawza|muaafza|harjana|harjaana|bharpai|bharpaai|chhoot|chhut|muft|mufat)",
	"(insaan|insan|vyakti|adhikari|adhikaari|pratinidhi|shikayat|shikaayat)", "(jod|jor) (du|dun|dunga|dungi|doon|doonga|doongi|denge|deta|deti|dete|raha|rahi)",

	// The same in Hindi.
	"(अपडेट|अपडेट्स|नोटिफिकेशन|नोटिफ़िकेशन|नोटिफाई|नोटिफ़ाई|अलर्ट|सूचित|सूचना|मैसेज|मेसेज|एसएमएस|ईमेल|संदेश|सन्देश|खबर|ख़बर)",
	"बता (दूंगा|दूँगा|दूंगी|दूँगी|देंगे|देंगी|देगा|देगी|दूं|दूँ)", "(बताऊंगा|बताऊँगा|बताऊंगी|बताऊँगी|बताएंगे|बताएँगे|बतायेंगे|बताएगा|बताएगी|बताते रहेंगे|बताता रहूंगा|बताती रहूंगी)",
	"जानकारी (\\S+ )?(दूंगा|दूँगा|दूंगी|दूँगी|देंगे|देता|देती|देते|मिलेगी|मिलती|भेज\\S*)",
	"(कॉल|कॉलबैक|संपर्क|सम्पर्क)", "(फोन|फ़ोन) (\\S+ )?(कर\\S*|आए\\S*|आये\\S*|आयेगा|लगा\\S*)", "बात (कर|करा|करवा)\\S*", "(पता|चेक) (कर|लगा)\\S*",
	"(रिफंड|रिफ़ंड|रिफण्ड|रिफन्ड)", "(पैसा|पैसे|पैसों|रुपये|रुपए|राशि|रकम|भुगतान) (\\S+ ){0,3}(वापस|वापिस|लौटा\\S*)", "(वापस|वापिस) (\\S+ )?(कर|मिल|दे|दि|दिला|हो)\\S*",
	"(मुआवजा|मुआवज़ा|हर्जाना|भरपाई|छूट|कूपन|वाउचर|कैशबैक|क्रेडिट|डिस्काउंट|मुफ्त|मुफ़्त)", "फ्री (\\S+ )?(में|मे|डिलीवरी|डिलिवरी|खाना|ऑर्डर)",
	"(एजेंट|एजेन्ट|प्रतिनिधि|अधिकारी|मैनेजर|सुपरवाइजर|सुपरवाइज़र|इंसान|व्यक्ति|टीम|कर्मचारी|हेल्पलाइन|शिकायत|कस्टमर केयर|कस्टमर सपोर्ट)",
	"(ट्रांसफर|ट्रांसफ़र)", "जोड़ (दूंगा|दूँगा|दूंगी|दूँगी|देंगे|देता|देती|देते|रहा|रही)",
)

// latinDo are the verbs that turn a Hinglish noun into something that somebody does.
const latinDo = "(kar|karu|karun|karta|karti|karte|karke|karega|karegi|karenge|karunga|karungi|karoonga|karoongi|kiya|" +
	"de|du|dun|dunga|dungi|doon|doonga|doongi|denge|dega|degi|deta|deti|dete|bhej|bheju|bhejunga|bhejungi|bhejenge|bhejega|bhejta|bhejte|" +
	"mil|milega|milegi|milenge|milta|milti|milte|aa|aayega|aaega|ayega|aega|aayegi|aati|laga|lagata|lagate|lagaunga|lagayenge)"
