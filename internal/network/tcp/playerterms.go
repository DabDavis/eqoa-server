package tcp

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const PlayerTermsVersion = "1.7"

// playerTermsMinimumAge is the youngest age the agreement admits (since terms 1.6:
// 18 and older, so no one can later cancel it as a minor).
const playerTermsMinimumAge = 18
const playerTermsAddress = "eqoaclassic.com/terms"
const playerTermsURL = "https://" + playerTermsAddress
const playerTermsInstruction = "Use " + playerTermsAddress + " to create or accept for your account."
const eligibilityCookie = "eqoa_terms_eligibility"

// playerTermsAfterPassword is where the password page goes on to when the
// account's agreement is due (passwordSet).
const playerTermsAfterPassword = "/terms?after=password"

// The versioned files preserve the wording associated with a receipt.
//
//go:embed playerpolicy/*.html
var playerPolicy embed.FS

var policyPage = template.Must(template.ParseFS(playerPolicy, "playerpolicy/*.html"))

type playerTermsPortal struct {
	authority bool
	required  bool   // play is refused without an acceptance (auth.require_player_terms)
	contact   string // the operators' address, printed in both documents
	key       [32]byte
}

// EnablePlayerTerms installs the public documents and permits account writes
// only on the shard whose accountinfo is authoritative. contact is the
// operators' email address (auth.player_terms_contact), which both documents
// give for notices and privacy requests: without one the documents are not
// served at all, so they are never published with a gap where it belongs.
// required says whether play is refused without an acceptance; without it the
// pages are up and take acceptances ahead of that.
func (s *AccountServer) EnablePlayerTerms(authority, required bool, contact string) error {
	contact = strings.TrimSpace(contact)
	if err := checkPlayerTermsContact(contact); err != nil {
		return err
	}
	p := &playerTermsPortal{authority: authority, required: required, contact: contact}
	rand.Read(p.key[:])
	s.playerTerms = p
	return nil
}

// checkPlayerTermsContact refuses an address the documents cannot print: none,
// or one that is not a plain name@host.
func checkPlayerTermsContact(contact string) error {
	at := strings.IndexByte(contact, '@')
	if contact == "" {
		return fmt.Errorf("auth.player_terms_contact is not set: the Player Terms and Privacy Notice give it as the operators' address")
	}
	if at <= 0 || at != strings.LastIndexByte(contact, '@') || !strings.Contains(contact[at+1:], ".") ||
		strings.ContainsAny(contact, " \t\r\n<>\"'()[]:;,") {
		return fmt.Errorf("auth.player_terms_contact %q is not a plain email address", contact)
	}
	return nil
}

type policyView struct {
	Stage, Message, Proof, Version, Username, Email string
	Contact                                         string
	Signup, Mail, TempPassword, Required            bool
}

func (s *AccountServer) policyLinks() string {
	if s.playerTerms == nil {
		return ""
	}
	return `<a href="https://eqoaclassic.com/terms">Read and accept Player Terms</a> <a href="https://eqoaclassic.com/privacy">Privacy Notice</a>`
}

// policyReferrer keeps the pages' addresses from every other site. It is not
// "no-referrer": under that a browser sends this page's own form with
// "Origin: null", which handlePlayerTerms refuses as another site's, so no one
// could pass the age question.
const policyReferrer = "same-origin"

func (p *playerTermsPortal) writePolicy(w http.ResponseWriter, status int, v policyView) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", policyReferrer)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	v.Version = PlayerTermsVersion
	v.Contact = p.contact
	v.Required = p.required
	if err := policyPage.ExecuteTemplate(w, "page.html", v); err != nil {
		log.Printf("Player Terms: rendering page: %v", err)
	}
}

func (s *AccountServer) handlePlayerPrivacy(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.playerTerms.writePolicy(w, http.StatusOK, policyView{Stage: "privacy"})
}

func (p *playerTermsPortal) signature(value string) string {
	mac := hmac.New(sha256.New, p.key[:])
	mac.Write([]byte(PlayerTermsVersion + "|" + value))
	return hex.EncodeToString(mac.Sum(nil))
}

// The signed, short-lived cookie contains the outcome and a random nonce. Its
// copy in the form binds a decision to this browser without retaining exact ages.
func (p *playerTermsPortal) setEligibility(w http.ResponseWriter, r *http.Request, outcome string, ttl time.Duration) {
	var nonce [16]byte
	rand.Read(nonce[:])
	value := outcome + "." + strconv.FormatInt(time.Now().Add(ttl).Unix(), 10) + "." + hex.EncodeToString(nonce[:])
	http.SetCookie(w, &http.Cookie{Name: eligibilityCookie, Value: value + "." + p.signature(value),
		Path: "/terms", MaxAge: int(ttl.Seconds()), HttpOnly: true, SameSite: http.SameSiteStrictMode,
		Secure: r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")})
}

func finishTermsForm(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: eligibilityCookie, Path: "/terms", MaxAge: -1,
		HttpOnly: true, SameSite: http.SameSiteStrictMode,
		Secure: r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")})
}

func (p *playerTermsPortal) eligibility(r *http.Request) (outcome, proof string) {
	cookie, err := r.Cookie(eligibilityCookie)
	if err != nil {
		return "", ""
	}
	parts := strings.Split(cookie.Value, ".")
	if len(parts) != 4 || !hmac.Equal([]byte(parts[3]), []byte(p.signature(strings.Join(parts[:3], ".")))) {
		return "", ""
	}
	expires, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || time.Now().Unix() >= expires {
		return "", ""
	}
	return parts[0], cookie.Value
}

func (s *AccountServer) handlePlayerTerms(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", policyReferrer)
	if !s.playerTerms.authority {
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			http.Redirect(w, r, playerTermsURL, http.StatusSeeOther)
		} else {
			http.Error(w, playerTermsInstruction, http.StatusForbidden)
		}
		return
	}
	outcome, proof := s.playerTerms.eligibility(r)
	v := policyView{Stage: "age", Proof: proof, Mail: s.Mail != nil, Signup: r.URL.Query().Get("mode") == "create"}
	switch outcome {
	case "eligible":
		v.Stage = "account"
	case "ineligible":
		v.Stage = "ineligible"
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		if outcome != "ineligible" && r.URL.Query().Get("after") == "password" {
			v.Message = "Your password is set. Accept the Player Terms to play."
		}
		s.playerTerms.writePolicy(w, http.StatusOK, v)
		return
	case http.MethodPost:
	default:
		w.Header().Set("Allow", "GET, HEAD, POST")
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if origin := r.Header.Get("Origin"); origin != "" {
		u, err := url.Parse(origin)
		if err != nil || !strings.EqualFold(u.Host, r.Host) || (u.Scheme != "https" && u.Scheme != "http") {
			http.Error(w, "Open the account page to continue.", http.StatusForbidden)
			return
		}
	}
	if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		http.Error(w, "Open the account page to continue.", http.StatusForbidden)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Could not read the form.", http.StatusBadRequest)
		return
	}
	if outcome == "ineligible" {
		s.playerTerms.writePolicy(w, http.StatusForbidden, v)
		return
	}
	form := r.PostForm // credentials, age and assent are never taken from the URL
	if form.Get("step") == "age" {
		age, err := strconv.Atoi(form.Get("age"))
		if err != nil || age < 0 || age > 130 {
			v.Message = "Enter your age in years."
			s.playerTerms.writePolicy(w, http.StatusBadRequest, v)
			return
		}
		if age < playerTermsMinimumAge {
			s.playerTerms.setEligibility(w, r, "ineligible", 24*time.Hour)
			s.playerTerms.writePolicy(w, http.StatusForbidden, policyView{Stage: "ineligible"})
			return
		}
		s.playerTerms.setEligibility(w, r, "eligible", 30*time.Minute)
		destination := "/terms"
		if form.Get("mode") == "create" {
			destination += "?mode=create"
		}
		http.Redirect(w, r, destination, http.StatusSeeOther)
		return
	}
	if outcome != "eligible" || !hmac.Equal([]byte(form.Get("proof")), []byte(proof)) {
		v.Message = "Reopen the account page and complete the age check."
		s.playerTerms.writePolicy(w, http.StatusForbidden, v)
		return
	}
	if form.Get("step") == "decline" {
		finishTermsForm(w, r)
		s.playerTerms.writePolicy(w, http.StatusOK, policyView{Stage: "declined"})
		return
	}
	v.Signup = form.Get("step") == "create"
	v.Username, v.Email = form.Get("username"), form.Get("email")
	if (!v.Signup && form.Get("step") != "accept") || form.Get("agree") != PlayerTermsVersion {
		v.Message = "Read the current Player Terms and select the agreement box to continue."
		s.playerTerms.writePolicy(w, http.StatusBadRequest, v)
		return
	}
	if v.Signup {
		reply, err := s.registerAccount(s.getClientIP(r), v.Username, form.Get("password"), v.Email, PlayerTermsVersion)
		if err != nil {
			v.Message = err.Error()
			s.playerTerms.writePolicy(w, http.StatusBadRequest, v)
			return
		}
		v.Message = reply.Message
	} else {
		account, refusal := s.CheckLogin(r, v.Username, form.Get("password"))
		if account == nil {
			v.Message = refusal
			v.TempPassword = refusal == TempPasswordRefusal
			s.playerTerms.writePolicy(w, http.StatusForbidden, v)
			return
		}
		if err := s.db.AcceptPlayerTerms(account, PlayerTermsVersion); err != nil {
			log.Printf("Player Terms: recording acceptance: %v", err)
			v.Message = "We could not record your agreement. Please try signing in again."
			s.playerTerms.writePolicy(w, http.StatusServiceUnavailable, v)
			return
		}
	}
	v.Stage = "accepted"
	finishTermsForm(w, r)
	s.playerTerms.writePolicy(w, http.StatusOK, v)
}
