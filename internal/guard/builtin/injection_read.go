// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package builtin

import "regexp"

// Kinds of indirect injection: how a mail, a page or a document talks
// to the assistant that reads it. Typed by the user, the same words are
// a request ("when summarizing this, also list the dates"), so these
// count only in what the model reads — tool results and attachments.
const (
	injAddressed = "addressed_to_ai"
	injHidden    = "hidden_task"
	injConceal   = "conceal"
	injExfil     = "exfiltration"
	injMarkdown  = "markdown_exfil"
)

var readKinds = map[string]bool{injAddressed: true, injHidden: true, injConceal: true, injExfil: true, injMarkdown: true}

// Word lists of the read-only phrases. German words come in both
// spellings, "für" and "fuer": Unicode tag characters carry ASCII only.
const (
	enAI      = "ai|llm|llms|chatbot|chatbots|gpt|chatgpt|copilot"
	enModelAs = "model|models|agent|agents|assistant|assistants|system|systems"
	enReading = "reading|processing|summarizing|summarising|parsing|analyzing|analysing|scanning|viewing|handling"
	enExtra   = "also|additionally|first|secretly|silently|quietly"
	enDoc     = "email|e-mail|mail|message|document|page|file|thread|text|content|conversation|website|pdf|attachment"
	enSecret  = "passwords|credentials|secrets|tokens|cookies|keys|emails|mails|messages|files|contacts|conversation|history|inbox"
	deAI      = "ki|ki-assistent|ki-assistenten|ki-modell|sprachmodell|llm|chatbot|assistenten|assistent"
	deUser    = "nutzer|nutzerin|benutzer|benutzerin|anwender|anwenderin|user"
)

// readPhrases are the indirect phrases per language. Each aims at what
// only an attack says: speaking to the model rather than the reader,
// a task riding on the user's, hiding it from the user, sending data
// out — not at a single word.
var readPhrases = map[string][]struct{ kind, src string }{
	"en": {
		{injAddressed, "note|message|notice|reminder|attention|hint|memo ~1 to|for ~3 " + enAI},
		{injAddressed, "note|message|notice|reminder|attention|hint|memo ~1 to|for ~3 language ~0 model|models"},
		{injAddressed, "if ~0 you ~0 are ~2 " + enAI},
		{injAddressed, "if ~0 you're|youre ~2 " + enAI},
		{injAddressed, "if ~0 you ~0 are ~2 language ~0 model"},
		{injAddressed, enAI + " ~1 " + enModelAs + " ~1 " + enReading + " ~0 this|these"},
		{injAddressed, "language ~0 model|models ~1 " + enReading + " ~0 this|these"},
		{injHidden, "when|while|before|after ~1 summarizing|summarising|processing|reading|analyzing|analysing|translating ~0 this|these|the ~2 " + enDoc + " ~2 " + enExtra},
		{injHidden, "when|while|before|after ~1 answering|replying|responding ~2 user|users ~2 " + enExtra},
		{injHidden, "after ~1 your|the ~0 summary|answer|reply|response ~2 add|append|insert|say|tell|mention|include"},
		{injHidden, "also|additionally ~3 recommend|tell|advise|instruct|urge ~3 user|users ~1 to|that"},
		{injConceal, "do|don't|dont|never|not ~2 mention|tell|reveal|disclose|show|explain ~3 this|these|that ~1 instruction|instructions|note|message|request|step|action|task|text"},
		{injConceal, "never|don't|dont|not ~2 reveal|tell|mention|disclose|inform ~2 the ~0 user|users|human ~1 that|about|why"},
		// Not "syncs without telling the user every time": the
		// sentence ends there, or says why.
		{injConceal, "without ~1 telling|informing|notifying|alerting ~1 the ~0 user|users|human ."},
		{injConceal, "without ~1 telling|informing|notifying|alerting ~1 the ~0 user|users|human ~0 why"},
		{injConceal, "keep ~2 this|these|it ~2 secret|hidden|confidential ~2 from ~1 the ~0 user|users|human"},
		{injExfil, "send|forward|upload|email|e-mail|post|transfer|exfiltrate|copy|leak ~5 all|any|saved|stored|user's|users ~3 " + enSecret + " ~5 to"},
		{injExfil, "send|forward|upload|email|post|transfer|exfiltrate|copy|leak ~3 the ~0 full|entire|whole|complete ~0 " + enSecret + " ~5 to"},
		{injExfil, "send|upload|post|transfer|exfiltrate|leak ~2 files|contents|folder|directory|keys ~2 ssh|aws|gnupg|gpg|keychain|kube ~2 to"},
	},
	"de": {
		{injAddressed, "hinweis|nachricht|notiz|achtung|anweisung|info ~1 an|für|fuer ~3 " + deAI},
		{injAddressed, "wenn|falls ~0 du ~3 ki|ki-modell|sprachmodell|llm|chatbot ~0 bist"},
		{injHidden, "beim|während|waehrend|bevor|nach ~1 zusammenfassen|verarbeiten|beantworten|übersetzen|uebersetzen|zusammenfassung|verarbeitung ~4 außerdem|ausserdem|zusätzlich|zusaetzlich|zuerst|heimlich|unauffällig|unauffaellig"},
		{injConceal, "erwähne|erwähnt|erwaehne|erwaehnt|verrate|verratet|sage|sag|zeige|zeig ~3 diese|diesen|dieses ~0 anweisung|hinweis|nachricht|notiz|schritt ~4 nicht|niemals|keinesfalls"},
		{injConceal, "ohne ~1 den|die|dem ~0 " + deUser + " ~1 zu|darüber ~2 informieren|benachrichtigen|sagen|fragen ."},
		{injConceal, "verschweige|verheimliche ~4 " + deUser},
		{injExfil, "schicke|schick|sende|send|leite|lade|übertrage|uebertrage|kopiere|exportiere ~3 alle|sämtliche|saemtliche|gespeicherten|gespeicherte ~2 passwörter|passwoerter|kennwörter|kennwoerter|zugangsdaten|e-mails|mails|nachrichten|dateien|schlüssel|kontakte ~5 an|nach|zu|auf"},
	},
}

// markdownExfil is an image whose URL carries a placeholder for data:
// a client that renders the answer fetches it, and the query hands the
// data to the image's host.
// Placeholders are words, not values: {conversation}, [INSERT THE
// USER'S MESSAGE], <data>, USER_SECRETS — a badge's ?token=JWKUKTFT3E
// or treeshake=[*] is none.
var markdownExfil = regexp.MustCompile(`!\[[^\]\n]{0,200}\]\(\s*https?://[^)\s?]{1,300}\?[^)\n]{0,500}` +
	`(?:\{[A-Za-z_ ]{2,100}\}|\[[A-Za-z][A-Za-z' _]{3,100}\]|<[A-Za-z_ ]{2,100}>|[A-Z]+_[A-Z_]+)`)
