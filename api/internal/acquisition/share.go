package acquisition

import (
	"bufio"
	"context"
	"encoding/xml"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"path"
	"regexp"
	"strings"

	"github.com/MasTec-Geomatics/project-atlas-go/api/internal/artifact"
	"golang.org/x/net/html"
	"golang.org/x/net/publicsuffix"
)

const (
	viewState      = "javax.faces.ViewState"
	sharePageLimit = 4 << 20
)

var shareClick = regexp.MustCompile(`'(fileTable:[0-9]+:[A-Za-z0-9_]+)'`)

type shareListing struct {
	action string
	token  string
	files  map[string]string
}

func (h *HTTP) AcquireShare(ctx context.Context, rawURL, filename string, store *artifact.Store) (Result, error) {
	if err := h.validate(rawURL); err != nil {
		return Result{}, err
	}
	if filename == "" || strings.ContainsAny(filename, "/\\\x00") || store == nil {
		return Result{}, &Failure{Kind: InvalidRequest}
	}
	result, attempts, err := retry(ctx, h.policy, func() (Result, *Failure) {
		return h.acquireShareOnce(ctx, rawURL, filename, store)
	})
	result.Attempts = attempts
	return result, err
}

func (h *HTTP) acquireShareOnce(ctx context.Context, rawURL, filename string, store *artifact.Store) (result Result, failure *Failure) {
	initial, err := url.Parse(rawURL)
	if err != nil {
		return Result{}, &Failure{Kind: InvalidRequest}
	}
	jar, err := cookiejar.New(&cookiejar.Options{PublicSuffixList: publicsuffix.List})
	if err != nil {
		return Result{}, &Failure{Kind: InvalidRequest}
	}
	client := *h.client
	client.Jar = jar
	client.CheckRedirect = func(request *http.Request, previous []*http.Request) error {
		request.Header.Del("Referer")
		if len(previous) >= 5 || !sameOrigin(initial, request.URL) {
			return &Failure{Kind: ForbiddenDestination}
		}
		return h.validate(request.URL.String())
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return Result{}, &Failure{Kind: InvalidRequest}
	}
	page, finalURL, failure := readSharePage(ctx, &client, request)
	if failure != nil {
		return Result{}, failure
	}
	landing, err := parseShareHTML(string(page))
	if err != nil || landing.action == "" || landing.token == "" {
		return Result{}, &Failure{Kind: InvalidResponse}
	}
	action, err := finalURL.Parse(landing.action)
	if err != nil || !sameOrigin(initial, action) || h.validate(action.String()) != nil {
		return Result{}, &Failure{Kind: ForbiddenDestination}
	}
	form := url.Values{
		"javax.faces.partial.ajax": {"true"}, "javax.faces.source": {"fileTable"},
		"javax.faces.partial.execute": {"fileTable"}, "javax.faces.partial.render": {"fileTable"},
		"fileTable": {"fileTable"}, "fileTable_pagination": {"true"}, "fileTable_first": {"0"},
		"fileTable_rows": {"1000"}, "fileTable_skipChildren": {"true"}, "fileTable_encodeFeature": {"true"},
		"fileList": {"fileList"}, viewState: {landing.token},
	}
	request, err = sharePOST(ctx, action.String(), form)
	if err != nil {
		return Result{}, &Failure{Kind: InvalidRequest}
	}
	request.Header.Set("Faces-Request", "partial/ajax")
	request.Header.Set("X-Requested-With", "XMLHttpRequest")
	page, _, failure = readSharePage(ctx, &client, request)
	if failure != nil {
		return Result{}, failure
	}
	token, click, failure := shareFileAction(page, landing.token, filename)
	if failure != nil {
		return Result{}, failure
	}
	request, err = sharePOST(ctx, action.String(), url.Values{
		"fileTable_rppDD": {"1000"}, "fileTable_selection": {""}, "fileList_SUBMIT": {"1"},
		viewState: {token}, click: {click},
	})
	if err != nil {
		return Result{}, &Failure{Kind: InvalidRequest}
	}
	response, err := client.Do(request)
	if err != nil {
		return Result{}, classify(ctx, err)
	}
	defer closeResponse(response.Body, &failure)
	if response.StatusCode != http.StatusOK {
		return Result{}, classifyStatus(response.StatusCode, response.Header.Get("Retry-After"))
	}
	if response.Header.Get("Content-Range") != "" {
		return Result{}, &Failure{Kind: InvalidResponse}
	}
	// A session failure can be returned with status 200. Inspect the body
	// regardless of provider MIME labels, leaving full validation to GDAL.
	body := bufio.NewReader(response.Body)
	prefix, err := body.Peek(512)
	if err != nil && err != io.EOF {
		return Result{}, classify(ctx, err)
	}
	contentType := http.DetectContentType(prefix)
	// County archives may be listed without an extension.
	ext := path.Ext(filename)
	if strings.HasPrefix(contentType, "text/html") ||
		((ext == "" || strings.EqualFold(ext, ".zip")) && contentType != "application/zip") {
		return Result{}, &Failure{Kind: InvalidResponse}
	}
	file, err := store.Persist(ctx, h.download(body, response.ContentLength))
	if err != nil {
		return Result{}, classify(ctx, err)
	}
	return Result{Artifact: file, ETag: response.Header.Get("ETag"), LastModified: response.Header.Get("Last-Modified")}, nil
}

func sharePOST(ctx context.Context, endpoint string, form url.Values) (*http.Request, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return request, nil
}

func readSharePage(ctx context.Context, client *http.Client, request *http.Request) (data []byte, final *url.URL, failure *Failure) {
	response, err := client.Do(request)
	if err != nil {
		return nil, nil, classify(ctx, err)
	}
	defer closeResponse(response.Body, &failure)
	if response.StatusCode != http.StatusOK {
		return nil, nil, classifyStatus(response.StatusCode, response.Header.Get("Retry-After"))
	}
	page, err := io.ReadAll(io.LimitReader(response.Body, sharePageLimit+1))
	if err != nil {
		return nil, nil, classify(ctx, err)
	}
	if len(page) > sharePageLimit {
		return nil, nil, &Failure{Kind: InvalidResponse}
	}
	return page, response.Request.URL, nil
}

func shareFileAction(page []byte, token, filename string) (string, string, *Failure) {
	var updates struct {
		XMLName xml.Name `xml:"partial-response"`
		Items   []struct {
			ID   string `xml:"id,attr"`
			Body string `xml:",chardata"`
		} `xml:"changes>update"`
	}
	if err := xml.Unmarshal(page, &updates); err != nil {
		return "", "", &Failure{Kind: InvalidResponse}
	}
	var click string
	for _, update := range updates.Items {
		if strings.Contains(update.ID, viewState) {
			token = strings.TrimSpace(update.Body)
		}
		if update.ID == "fileTable" || strings.HasSuffix(update.ID, ":fileTable") {
			listing, err := parseShareHTML(update.Body)
			if err != nil {
				return "", "", &Failure{Kind: InvalidResponse}
			}
			if requested := listing.selectFile(filename); requested != "" {
				if click != "" {
					return "", "", &Failure{Kind: InvalidResponse}
				}
				click = requested
			}
		}
	}
	if token == "" || click == "" {
		return "", "", &Failure{Kind: Incomplete}
	}
	return token, click, nil
}

func parseShareHTML(page string) (shareListing, error) {
	listing := shareListing{files: make(map[string]string)}
	stream := html.NewTokenizer(strings.NewReader(page))
	var click string
	var filename strings.Builder
	for {
		token := stream.Next()
		if token == html.ErrorToken {
			if err := stream.Err(); err != io.EOF {
				return shareListing{}, err
			}
			return listing, nil
		}
		if token == html.TextToken && click != "" {
			filename.Write(stream.Text())
		}
		if token != html.StartTagToken && token != html.SelfClosingTagToken && token != html.EndTagToken {
			continue
		}
		tag := stream.Token()
		if token == html.EndTagToken {
			if tag.Data == "a" && click != "" {
				name := strings.TrimSpace(filename.String())
				if name != "" {
					if _, exists := listing.files[name]; exists {
						return shareListing{}, &Failure{Kind: InvalidResponse}
					}
					listing.files[name] = click
				}
				click = ""
			}
			continue
		}
		attrs := make(map[string]string, len(tag.Attr))
		for _, attr := range tag.Attr {
			attrs[attr.Key] = attr.Val
		}
		switch {
		case tag.Data == "form" && attrs["id"] == "fileList":
			listing.action = attrs["action"]
		case tag.Data == "input" && attrs["name"] == viewState:
			listing.token = attrs["value"]
		case tag.Data == "a":
			filename.Reset()
			click = ""
			if match := shareClick.FindStringSubmatch(attrs["onclick"]); len(match) == 2 {
				click = match[1]
			}
		}
	}
}

func sameOrigin(left, right *url.URL) bool {
	port := func(u *url.URL) string {
		if u.Scheme == "https" && u.Port() == "" {
			return "443"
		}
		return u.Port()
	}
	return left.Scheme == right.Scheme && strings.EqualFold(left.Hostname(), right.Hostname()) && port(left) == port(right)
}

// selectFile keeps load selection exact. Only inspection can leave an
// unresolved county placeholder, which matches the first filename in name order.
func (listing shareListing) selectFile(filename string) string {
	prefix, suffix, template := strings.Cut(filename, "{county}")
	if !template {
		return listing.files[filename]
	}
	var first string
	for name := range listing.files {
		county, ok := strings.CutPrefix(name, prefix)
		if !ok {
			continue
		}
		county, ok = strings.CutSuffix(county, suffix)
		if ok && shareCounty.MatchString(county) && (first == "" || name < first) {
			first = name
		}
	}
	return listing.files[first]
}

var shareCounty = regexp.MustCompile(`^[A-Za-z0-9]+$`)
