package ui

import (
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/arthurdaquinosilva/parley/internal/explain"
	"github.com/arthurdaquinosilva/tuikit/chrome"
	"github.com/arthurdaquinosilva/tuikit/learn"
	"github.com/arthurdaquinosilva/tuikit/widget"
)

const learnIntro = "What a client and a server say to each other over HTTP, and how to read it when it goes wrong."

// Topics that no finding names.
const (
	topicFiles   = "Saved requests and tests"
	topicSecrets = "Variables and secrets"
	topicParley  = "What parley adds and changes"
)

// topics explain what parley shows. The titles that come from package
// explain are those its findings name, so that w opens the right page.
var topics = []learn.Topic{
	{Title: explain.TopicMethods, Source: "RFC 9110, section 9", Body: []string{
		"The method says what you want done with what the URL names. GET reads it, HEAD reads only the headers, POST hands something over to be processed, PUT puts something in its place, PATCH changes a part, DELETE removes it, and OPTIONS asks what is possible.",
		"GET, HEAD and OPTIONS are safe: they are not meant to change anything, so caches, crawlers and browsers send them freely. A server that deletes on GET will regret it.",
		"PUT and DELETE are idempotent: twice does the same as once. That is why a client may send them again when a connection dies and it cannot know whether the first one arrived. A POST sent twice may order two books, so nothing repeats it for you.",
	}},
	{Title: explain.TopicStatus, Source: "RFC 9110, section 15", Body: []string{
		"The first digit is the message. 2xx: it worked. 3xx: look elsewhere, or use the copy you have. 4xx: the request is at fault, and sending the same one again will not help. 5xx: the server is at fault, and it may help later.",
		"201 created something, and its address is in Location. 202 accepted the work and has not done it yet. 204 worked and has nothing to say. 304 says that your cached copy is still good.",
		"401 means \"I do not know who you are\", 403 \"I know, and no\". 404 may also hide something you may not see. 409 is a clash with what is there; 422 is well formed and still wrong. 429 is too fast.",
		"502, 503 and 504 usually come from a proxy or load balancer before the server: 502, the service behind it answered nonsense or died; 503, there is none to ask; 504, it took too long.",
	}},
	{Title: explain.TopicBodies, Source: "RFC 9110, section 8; RFC 7578 for forms", Body: []string{
		"Content-Type says what a body is: application/json, text/html, image/png. Without the right one a server may not even look at the body, and answers 415 or 400. The usual types to send are JSON, application/x-www-form-urlencoded (what a plain HTML form sends: a=1&b=2), and multipart/form-data, for files.",
		"Accept is the other direction: what the client would like to get. Many servers ignore it.",
		"Content-Length is the body's size in bytes. A server that does not know it in advance sends the body in chunks (HTTP/1.1) or in frames (HTTP/2) until it says that this was the last. A body that ends before that is not whole, and parley says so.",
		"Content-Encoding is compression on the way: gzip, usually. A client offers it with Accept-Encoding (curl's and parley's --compressed). It costs the server some work and often saves four fifths of a text's size.",
	}},
	{Title: explain.TopicRedirects, Source: "RFC 9110, section 15.4", Body: []string{
		"A 3xx with a Location sends the client to another address: 301 and 308 for good, 302, 303 and 307 for now. Every step costs a round trip, and a new name or server costs a whole new connection.",
		"After 301, 302 and 303 a POST turns into a GET without a body. That was a mistake of early browsers, and everybody kept it. 307 and 308 were added to say: same method, same body.",
		"parley follows redirects with -L, and in .http files. Logins, cookies and headers from variables go only to the same scheme, host and port. A server you trust may be made to redirect you to one you should not.",
	}},
	{Title: explain.TopicCaching, Source: "RFC 9111", Body: []string{
		"Cache-Control is the server's word on keeping a response: max-age=600 is good for ten minutes, no-cache may be kept but has to be checked each time, no-store may not be kept at all, and private is for the browser and not for shared caches.",
		"An ETag names a version of the content. The client sends it back in If-None-Match, and gets a 304 without a body if nothing changed. In If-Match it guards a write: change this only if it is still the version I read.",
		"Age says how many seconds a cache on the way has held the response. If you see it, you did not reach the server itself. X-Cache and similar headers say whether the cache had it (HIT) or had to ask (MISS). Vary names the request headers that make a different answer.",
		"parley keeps no cache: each request goes out. Send If-None-Match yourself to see a 304.",
	}},
	{Title: explain.TopicCookies, Source: "RFC 6265", Body: []string{
		"HTTP remembers nothing: each request stands alone. A cookie is how a server recognizes you: it sends Set-Cookie: sid=abc once, and the client sends Cookie: sid=abc with each request from then on.",
		"Its attributes limit it. HttpOnly hides it from scripts, Secure keeps it off unencrypted connections, SameSite stops other sites' pages from using it, Domain and Path say where it goes, and Max-Age how long it lives. A session cookie is as good as a password, so parley hides it.",
		"parley sends cookies you give with -b, or a file of them, and keeps new ones in the file you name with -c. Without those it forgets them after the request.",
	}},
	{Title: explain.TopicAuth, Source: "RFC 9110, section 11; RFC 6750", Body: []string{
		"A login travels in the Authorization header. Basic is user:password in base64, which is not encryption: anyone can turn it back. Bearer is a token: whoever holds it, is you. Many services use a header of their own, such as X-Api-Key.",
		"A 401 should come with WWW-Authenticate, which says what kind of login the server wants. If you sent one, it was wrong or has expired; tokens often live for an hour.",
		"A JWT is a token with content: three parts with dots between them, the middle one base64 JSON with the user and the time it expires (exp). It is signed, not secret.",
		"Send none of these over http://. parley warns if you do.",
	}},
	{Title: explain.TopicCORS, Source: "the Fetch standard, fetch.spec.whatwg.org", Body: []string{
		"CORS is a rule of browsers, not of servers. A script on one site may send a request to another, but may read the answer only if that server allows it with Access-Control-Allow-Origin. So a request that works in parley can fail in a browser: parley has no such rule.",
		"For anything but simple requests (another method than GET, HEAD or POST, a JSON body, a header of your own) the browser asks first: an OPTIONS request with Origin, Access-Control-Request-Method and Access-Control-Request-Headers. This is the preflight. The server must answer it with a 2xx and the matching Access-Control-Allow headers, without asking for a login.",
		"To see what a browser would: parley OPTIONS api.dev/users Origin:https://app.dev Access-Control-Request-Method:POST",
	}},
	{Title: explain.TopicTLS, Source: "RFC 8446; the certificate the server sent", Body: []string{
		"https is HTTP inside TLS, which does two things: nobody on the way can read or change what is said, and the server proves that it is who its name says. The proof is a certificate, signed by an authority, which another may have signed, up to one your system knows.",
		"What goes wrong: it has expired; it is for another name; nobody known signed it (a company's own authority, or a server's own signature); or the server forgot to send the certificate in the middle of the chain, which browsers often hide and other clients do not.",
		"--cacert FILE adds an authority of your own, which is the right answer for internal servers. -k goes on without any check: then you may be talking to anyone. parley says so for as long as it is the case.",
		"With a client certificate (--cert, --key) the client proves who it is too.",
	}},
	{Title: explain.TopicVersions, Source: "RFC 9112, 9113 and 9114", Body: []string{
		"HTTP/1.1 is text over a connection that takes one request at a time; browsers open six to go faster. HTTP/2 is the same methods, headers and statuses in binary frames, with many requests at once on one connection, and compressed headers. HTTP/3 does that over QUIC, on UDP, so that one lost packet does not hold up all the others.",
		"The client and the server choose during the TLS handshake: the client lists h2 and http/1.1 (this is ALPN), and the server picks. So HTTP/2 is in practice always encrypted. --http1.1 asks for the old one, which helps to find out whether a problem comes from HTTP/2.",
		"For a single request the version makes little difference. Header names are the same in upper and lower case; HTTP/2 sends them in lower case, and parley shows all in one way.",
	}},
	{Title: explain.TopicTiming, Source: "parley's own clock, around each step", Body: []string{
		"DNS turns the name into an address: nothing when it is cached, tens of milliseconds when not. Connect is one round trip, the distance to the server and back. TLS is one more round trip, or two with version 1.2. Send is usually nothing, unless you upload. Wait is one round trip plus the server's work: compare it with Connect, and the difference is the server's own. Download is the rest of the body.",
		"So a long Connect is distance or a lost packet (a retry comes after about a second); a long Wait is the server; a long Download is the size, or the line.",
		"A connection that is used again skips DNS, Connect and TLS, which is why the second step of a redirect to the same server is faster. For a new request parley always opens a new connection, so what you see is the first visit's cost.",
		"In Why, p asks plumb about the layers below. It makes measurements of its own, so its numbers are not those of your request.",
	}},
	{Title: explain.TopicFailures, Source: "the errors of the system's network calls", Body: []string{
		"Each failure says how far the request got. The name does not exist: nothing was sent. Refused: the machine is there, and said that nothing listens on that port. Unreachable: a router, or your own machine, knows no way there.",
		"A timeout while connecting is silence: a firewall that drops packets, or a machine that is off. A timeout while waiting is another thing altogether: the server took the request, and is still working or stuck.",
		"Reset: the connection was closed in the middle, by a crash or by something on the way. Not HTTP: something else listens there, or http and https were mixed up. When only a part of the response came, parley shows that part and says that it is not whole.",
		"After a timeout or a reset you cannot know whether the server did what you asked. For a POST, look before you send it again.",
	}},
	{Title: explain.TopicProxies, Source: "http_proxy, https_proxy, all_proxy, no_proxy; RFC 9110, section 7", Body: []string{
		"A proxy makes the request in your place. For http:// it reads all that is said. For https:// the client asks it with CONNECT for a tunnel, and the proxy sees only the name of the server. A company's proxy may still open it, with a certificate of its own that your machine was told to trust; you see it in the issuer.",
		"The environment's variables apply to parley as to curl, but never to localhost. -x names a proxy for one request, and --noproxy '*' uses none.",
		"A reverse proxy stands on the other side, before the servers: nginx, a load balancer, a CDN. You always talk to it, and 502 and 504 are its own words.",
	}},
	{Title: topicSecrets, Source: "the environment, .env, the system's keychain", Body: []string{
		"$NAME in a request is filled in when it is sent, and stays a name everywhere else: in the history, in saved files, in the curl command you copy. parley looks in the environment, then in .env in this folder or above it, then in the keychain, where parley secret set NAME puts a value.",
		"Whatever looks like a secret by its name (Authorization, cookies, API keys, passwords, tokens) or comes from the keychain is shown as ••••••. S shows them. What you type yourself in the editor is not hidden: use $NAME, also so that it does not stay on your screen.",
		"The history keeps the start of each response in a file only you can read, without these secrets. history = 0 in the settings turns it off.",
	}},
	{Title: topicFiles, Source: ".http files, as in JetBrains' editors and VS Code", Body: []string{
		"A .http file holds requests with ### between them. {{name}} is a variable from the file or the environment; {{login.response.body.$.token}} is a value from the response of the request named login, which is sent first when it is needed.",
		"Environments are in http-client.env.json, and their secrets in http-client.private.env.json, which git should ignore. One named production, or marked with \"$production\": true, asks before each request that writes.",
		"# @expect status 200, # @expect json $.id == 7 and # @expect time < 500ms are tests. They are comments, so other tools still read the file. t runs a file's tests, and so does parley test in CI, which can also write JUnit XML.",
	}},
	{Title: topicParley, Source: "Sent, beside the response", Body: []string{
		"Sent shows what went out, with a mark at the headers that you did not write: Host, User-Agent, Accept: */*, and a Content-Type that follows from the body. \"Accept:\" with nothing after it sends none.",
		"A URL without a scheme is https, except on this machine. A body from -d that is JSON is labelled as JSON, where curl would call it a form.",
		"parley sends a request once. Only --retry, or a redirect, makes it send more, and each step is shown. If Go's own HTTP library had to use a second connection, parley says that too.",
	}},
}

func (m *Model) sizeLearn() {
	w, h := chrome.BodySize(m.w, m.h)
	m.learn.Width, m.learn.Height = max(0, widget.CardInner(w)), max(0, widget.CardBody(h))
	m.learn.SetContent(learn.Render(learnIntro, topics, m.learn.Width))
}

// openLearn shows the page with a title, over the view it was asked from.
func (m *Model) openLearn(title string) {
	if m.tab != tabLearn {
		m.learning = true
	}
	m.learn.GotoTop()
	// A title may wrap in a narrow terminal: its first words are enough.
	start := []rune("● " + title)
	start = start[:min(len(start), max(m.learn.Width-12, 8), 30)]
	for i, l := range strings.Split(learn.Render(learnIntro, topics, m.learn.Width), "\n") {
		if strings.HasPrefix(ansi.Strip(l), strings.TrimSpace(string(start))) {
			m.learn.SetYOffset(i)
			return
		}
	}
}
