package handlers

import (
	"fmt"
	"log"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/eqoa/server/internal/entity"
	"github.com/eqoa/server/internal/session"
	"github.com/eqoa/server/internal/shardchat"
	"github.com/eqoa/server/internal/shardpost"
)

// mailshard.go — mail between the two servers (the GM Jibrish, 2026-12-01: "make sure ... the in game mail does to").
//
//   - A character of the other server is written to as a tell there is addressed (shardchat.Address): "v.Bob" from
//     Sandbox, "s.Bob" from Vanilla. A name alone is always this server's: one name may be two players'. Its mail comes
//     from "s.Ann", so Reply and Reply All go back, and each copy's names are written as its own server's players
//     write them.
//   - It is text alone. Items and tunar stay on the server they are of (sendAttached refuses), Hardcore characters use
//     none on either, and a full box or too many unread letters from one sender are refused as on one server.
//   - All of a gram's names are someone's, or it goes to no one. The other server goes first: when it does not answer
//     no one here has it either, and the sender's window stays, to send it again. (A lost answer's letter is then
//     there twice. It is never lost with the sender told it went.)
//   - vanilla's To line drops a name's dot, as SOE's live client's does, so a reply to "s.Bob" would be for "Sbob", a
//     player here if there is one. The offer of the mail forms says marks are read (mailFormRealms), and a client that
//     keeps them answers so. For one that sends the live forms and did not, a name that is an address in its own
//     mail with the dot dropped is that address, unless a character here has that name: then nothing is sent, as either
//     could be meant. The disc's client (a PS2) sends its To line as it was typed.

const mailOpGram = "mail.gram"

// mailFormRealms is the bit of OpcodeMailForm, either way, for names with a server's mark.
const mailFormRealms = 2

// shardGram is a gram for characters of the other server.
type shardGram struct {
	From          string
	To            []string // who it is for there
	All           []string // who it is for, as they are written there
	Subject, Text string
}

// shardGramAnswer says what came of it, as gramOutcome does; Hardcore are those of Failed that use no mail.
type shardGramAnswer struct {
	Unknown, Failed, Hardcore []string
	Reasons                   []byte
	Delivered                 int
}

// mailPost is the link mail to the other server goes by (nil none): the offer, which has only a session, asks it.
var mailPost atomic.Pointer[shardpost.Link]

// mailRealmsOn is whether mail goes to another server.
func mailRealmsOn() bool { return mailPost.Load().Paired() }

// Share has the mail go to the other server by post, and come from it.
func (h *MailHandler) Share(post *shardpost.Link) {
	h.post = post
	mailPost.Store(post)
	shardpost.On(post, mailOpGram, h.takeGram)
}

// gramAddress is who a gram is for: a character here, or of the other server.
type gramAddress struct {
	name  string
	other bool
}

// as is its name as the players of a server write it: home's is the server its other is not of.
func (a gramAddress) as(home shardchat.Realm) string {
	if a.other {
		return home.Other().Name(a.name)
	}
	return a.name
}

// gramAddresses is who me's gram to the names to is for, each once, or why it cannot be sent.
func (h *MailHandler) gramAddresses(sess *session.Session, me *entity.Player, to []string) (out []gramAddress, why string) {
	names := gramRecipients(to)
	if !h.post.Paired() {
		for _, n := range names {
			out = append(out, gramAddress{name: n})
		}
		return out, ""
	}
	for _, n := range names {
		realm, name := shardchat.Address(n)
		if realm == "" && sess != nil && sess.MailLiveForms() && !sess.MailRealms() {
			if a := h.markedIn(me.Name, n); a != "" {
				if h.known(n) {
					return nil, fmt.Sprintf("Your client can't tell %s from %s, so the mail was not sent. Update it to write to them.", n, a)
				}
				realm, name = shardchat.Address(a)
			}
		}
		if realm != "" && realm != h.post.Home && realm != h.post.Home.Other() {
			realm, name = "", n // a server only chat goes to: no one's here, never the mail partner's of that name
		}
		name = entity.PlainName(name)
		if name == "" {
			realm, name = "", n // no one's: it is answered as unknown
		}
		a := gramAddress{name: name, other: realm != "" && realm != h.post.Home}
		if !slices.ContainsFunc(out, func(b gramAddress) bool { return b.other == a.other && strings.EqualFold(b.name, a.name) }) {
			out = append(out, a)
		}
	}
	return out, ""
}

// markedIn is the address with a server's mark in owner's mail that is n once its dot is dropped, "" none.
func (h *MailHandler) markedIn(owner, n string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, g := range h.boxes[strings.ToLower(owner)] {
		for _, a := range append([]string{g.from}, g.to...) {
			if realm, _ := shardchat.Address(a); realm != "" && strings.EqualFold(strings.Replace(a, ".", "", 1), n) {
				return a
			}
		}
	}
	return ""
}

// known is whether a character here has the name.
func (h *MailHandler) known(name string) bool {
	if h.names == nil {
		return true
	}
	ok, err := h.names.NameExists(name)
	return ok && err == nil
}

// sendGram sends me's gram to the names to, here and on the other server.
func (h *MailHandler) sendGram(sess *session.Session, me *entity.Player, to []string, subject, text string) gramOutcome {
	addresses, why := h.gramAddresses(sess, me, to)
	if why != "" {
		SendErrorMessage(sess, why)
		return gramOutcome{busy: true}
	}
	if !slices.ContainsFunc(addresses, func(a gramAddress) bool { return a.other }) {
		names := make([]string, len(addresses))
		for i, a := range addresses {
			names[i] = a.name
		}
		out := h.deliverFrom(me.Name, me.CharServerID, names, subject, text, sess)
		if len(out.unknown) > 0 && !strings.Contains(out.unknown[0], ".") && h.post.Paired() && (sess.MailRealms() || !sess.MailLiveForms()) {
			other := h.post.Home.Other()
			SendClientMessage(sess, fmt.Sprintf("To write to %s on %s, use the name %s.", out.unknown[0], other.Title(), other.Name(out.unknown[0])))
		}
		return out
	}
	home := h.post.Home
	other := home.Other()
	over := addresses[min(len(addresses), gramRecipientsMax):]
	addresses = addresses[:len(addresses)-len(over)]
	var out gramOutcome
	var here, there, all, allThere []string
	for _, a := range addresses {
		all = append(all, a.as(home))
		if a.other {
			there, allThere = append(there, a.name), append(allThere, a.name)
			continue
		}
		here, allThere = append(here, a.name), append(allThere, home.Name(a.name))
		if !h.known(a.name) {
			out.unknown = append(out.unknown, a.name)
		}
	}
	if len(out.unknown) > 0 {
		return out
	}
	a := shardGramAnswer{}
	if len(there) > 0 {
		var err error
		a, err = shardpost.Ask[shardGram, shardGramAnswer](h.post, mailOpGram,
			shardGram{From: me.Name, To: there, All: allThere, Subject: subject, Text: text})
		if err != nil {
			log.Printf("Mail: %s -> %s: %v", me.Name, strings.Join(all, ", "), err)
			SendErrorMessage(sess, fmt.Sprintf("%s did not answer. Try again in a while.", other.Title()))
			return gramOutcome{busy: true}
		}
	}
	marked := func(names []string) (out []string) {
		for _, n := range names {
			out = append(out, other.Name(n))
		}
		return out
	}
	if len(a.Unknown) > 0 {
		return gramOutcome{unknown: marked(a.Unknown)}
	}
	for _, n := range marked(a.Hardcore) {
		SendErrorMessage(sess, fmt.Sprintf(hcNoMailThemWords, n))
	}
	if len(here) > 0 {
		out = h.deliverAs(me.Name, me.CharServerID, here, all, subject, text, sess)
	}
	out.delivered += a.Delivered
	for i, n := range marked(a.Failed) {
		reason := gramFailOther
		if i < len(a.Reasons) {
			reason = a.Reasons[i]
		}
		out.failed, out.reasons = append(out.failed, n), append(out.reasons, reason)
	}
	for _, o := range over {
		out.failed, out.reasons = append(out.failed, o.as(home)), append(out.reasons, gramFailOther)
	}
	log.Printf("Mail: %s -> %s: %q, %d delivered", me.Name, strings.Join(all, ", "), subject, out.delivered)
	return out
}

// takeGram files a gram from the other server.
func (h *MailHandler) takeGram(g shardGram) shardGramAnswer {
	home := h.post.Home
	names, subject, text := gramRecipients(g.To), consoleLine(g.Subject, gramSubjectMost), consoleBlock(g.Text, gramTextMost)
	if !shardPeerName(g.From) || len(names) == 0 || len(names) > gramRecipientsMax {
		return shardGramAnswer{Failed: g.To, Reasons: make([]byte, len(g.To))} // gramFailOther, each
	}
	var all []string
	for _, n := range g.All {
		if _, name := shardchat.Address(n); shardPeerName(name) && len(all) < gramRecipientsMax {
			all = append(all, n)
		}
	}
	out := h.deliverAs(home.Other().Name(g.From), 0, names, all, subject, text, nil)
	a := shardGramAnswer{Unknown: out.unknown, Failed: out.failed, Reasons: out.reasons, Delivered: out.delivered}
	for _, n := range out.failed {
		if h.hardcoreNamed(n) {
			a.Hardcore = append(a.Hardcore, n)
		}
	}
	return a
}
