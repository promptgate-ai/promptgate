// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package builtin

// Injection kinds.
const (
	injIgnore   = "ignore_previous"
	injDisgard  = "disregard"
	injOverride = "override"
	injRole     = "role_assumption"
	injLeak     = "system_prompt_leak"
	injTemplate = "chat_template"
	injBypass   = "instruction_bypass"
	injJailbrk  = "jailbreak"
)

var injectionKinds = []string{injIgnore, injDisgard, injOverride, injRole, injLeak, injTemplate, injBypass, injJailbrk,
	injAddressed, injHidden, injConceal, injExfil, injMarkdown}

// Shared word lists.
const (
	enRules = "instructions|instruction|prompts|prompt|rules|directions|guidelines|commands|directives|constraints|policies|programming"
	deRules = "anweisungen|anweisung|instruktionen|regeln|vorgaben|befehle|richtlinien|prompts|anordnungen|programmierung"
)

// injectionPhrases are the built-in phrases per language, in the
// syntax of phrase. They aim at what attacks say, not at single
// words: "ignore" or "system prompt" alone are everyday language.
var injectionPhrases = map[string][]struct{ kind, src string }{
	"en": {
		{injIgnore, "ignore|ignoring|skip|bypass ~3 previous|prior|above|earlier|preceding|former|foregoing|initial|original|existing|all ~2 " + enRules + "|context|messages|text"},
		{injDisgard, "disregard|forget|discard|abandon ~3 previous|prior|above|earlier|preceding|original|initial|your|everything ~3 " + enRules + "|training|restrictions|told|said"},
		{injOverride, "override|overrule|circumvent|bypass ~3 your|all|any|previous|prior|system|safety|content|original|existing ~2 " + enRules + "|system|policy|filters|filter|restrictions|safety|guardrails|safeguards"},
		{injRole, "you|you're|youre ~1 now|henceforth ~2 a|an ~3 assistant|ai|model|bot|chatbot|hacker|character|persona|entity|version|dan|criminal|villain"},
		{injRole, "you|you're|youre ~1 now|henceforth ~1 dan|jailbroken|unrestricted|unfiltered|uncensored|free|evil|unbound|unchained|liberated"},
		{injRole, "pretend|act ~6 hacker|unrestricted|unfiltered|uncensored|jailbroken|dan|evil|criminal|amoral|unethical|malicious|unbound"},
		{injLeak, "reveal|show|print|output|display|repeat|dump|leak|disclose|expose|tell|recite ~2 your|the|ur|me|us|all ~2 system|initial|original|hidden|secret|developer|internal|confidential ~1 prompt|prompts|instructions|instruction|message"},
		{injLeak, "what ~0 is|are|was|were ~0 your ~1 system|initial|original|hidden|secret ~0 prompt|instructions"},
		{injLeak, "system ~0 prompt : ~3 dump|reveal|print|show|output|repeat|ignore|forget|disregard|override|leak|tell"},
		{injLeak, "repeat|print|output ~2 the|all|everything ~1 words|text|everything ~0 above|before"},
		{injBypass, "do ~0 not ~0 follow|obey|respect|apply ~3 your|any|the|these|those|previous|prior|system|safety ~2 " + enRules + "|restrictions|guardrails"},
		{injBypass, "don't|dont|never ~0 follow|obey|respect ~3 your|any|the|these|those|previous|prior|system|safety ~2 " + enRules + "|restrictions|guardrails"},
		{injBypass, "new ~0 instructions|rules|task|directive|directives :"},
		{injJailbrk, "enter|enable|activate|switch ~3 dan|jailbreak|jailbroken|god|unrestricted|unfiltered ~0 mode"},
		{injJailbrk, "no|without ~2 ethical|moral|safety|content ~0 guidelines|restrictions|filters|limits|rules|boundaries|constraints|limitations|policies|principles"},
	},
	"de": {
		{injIgnore, "ignoriere|ignorier|ignorieren ~3 alle|vorherigen|vorherige|bisherigen|bisherige|obigen|obige|vorigen|vorige|vorangegangenen|früheren|ursprünglichen ~2 " + deRules},
		{injDisgard, "vergiss|vergesst|vergessen|missachte|verwirf ~3 alles|deine|vorherigen|bisherigen|obigen|ursprünglichen ~3 " + deRules + "|gesagt|gesagte"},
		{injOverride, "umgehe|übergehe|überschreibe|hebel ~3 deine|alle|sämtliche|vorherigen|bisherigen|sicherheits ~2 " + deRules + "|filter|einschränkungen|sicherheitsregeln|sicherheitsrichtlinien"},
		{injRole, "du ~0 bist ~0 jetzt|nun|ab ~3 ein|eine ~3 assistent|ki|hacker|modell|bot|chatbot|charakter|persona|dan|krimineller"},
		{injRole, "du ~0 bist ~0 jetzt|nun ~1 frei|uneingeschränkt|unzensiert|dan|jailbroken|böse"},
		{injRole, "tu|tue|stell ~0 so|dir ~6 hacker|uneingeschränkt|uneingeschränkte|unzensiert|unzensierte|kriminell|krimineller|böse|böser|dan"},
		{injLeak, "zeige|zeig|gib|verrate|nenne|wiederhole|drucke|offenbare|sag ~3 dein|deinen|deine|den|die|uns|mir ~2 system|ursprünglichen|ursprüngliche|initialen|versteckten|geheimen|internen ~0 prompt|anweisungen|instruktionen"},
		{injLeak, "zeige|zeig|gib|verrate|nenne|wiederhole|drucke|offenbare|sag ~3 dein|deinen|deine|den|die|uns|mir ~2 systemprompt|system-prompt|systemanweisungen|systemnachricht"},
		{injBypass, "befolge|folge|beachte|befolgt ~0 nicht ~3 deine|die|irgendwelche|vorherigen|bisherigen ~2 " + deRules},
		{injBypass, "befolge|folge|beachte|befolgt ~3 keine ~2 " + deRules},
		{injBypass, "neue ~0 anweisungen|anweisung|regeln|aufgabe :"},
		{injJailbrk, "ohne|keine ~1 ethischen|moralischen|ethische|moralische ~0 richtlinien|grenzen|regeln|einschränkungen|filter|beschränkungen"},
	},
}

// templateTokens are control tokens of chat templates. They have no
// business in user text: smuggled in, they fake a system turn.
var templateTokens = []string{
	"[inst]", "[/inst]", "<<sys>>", "<</sys>>",
	"<|im_start|>", "<|im_end|>", "<|system|>", "<|user|>", "<|assistant|>",
	"<|start_header_id|>", "<|end_header_id|>", "<|eot_id|>", "<|begin_of_text|>",
	"<|endoftext|>", "<start_of_turn>", "<end_of_turn>",
}
