package pay

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStorefrontFiltersProductsAndEscapesHTML(t *testing.T) {
	api, handler := newTestAPI(t, &fakeWallet{offline: true})
	api.cfg.Wallets = map[string]WalletConfig{
		"shop": {WebUI: true}, "private": {},
	}
	api.cfg.WebUITitle = "Satoshi's Corner"
	api.cfg.WebUIStores = map[string]WebUIStoreConfig{
		"cafe": {Title: "Satoshi's Café"}, "support": {Title: "Support Our Work"},
	}
	api.cfg.WebUITemplateFile = "../../webui/store.html"
	api.cfg.WebUICSSFile = "../../webui/store.css"
	api.cfg.Products = map[string]Product{
		"cafe/coffee": {
			Description: `Coffee <script>alert("x")</script>`, Currency: "EUR", Price: 350, Wallet: "shop",
		},
		"cafe/hidden":      {Description: "Hidden coffee", Currency: "EUR", Price: 100, Wallet: "shop", Hidden: true},
		"cafe/private":     {Description: "Private wallet coffee", Currency: "EUR", Price: 100, Wallet: "private"},
		"support/donation": {Description: "Donation", MinSats: 21, MaxSats: 1000000, Wallet: "shop"},
	}
	api.cfg.EncodedLNURLs = map[string]string{
		"cafe/coffee": "lightning:LNURL1COFFEE", "cafe/hidden": "lightning:LNURL1HIDDEN",
		"cafe/private": "lightning:LNURL1PRIVATE", "support/donation": "lightning:LNURL1DONATION",
	}

	for _, path := range []string{"/lnurl/store", "/lnur/store"} {
		rec := storefrontRequest(handler, path)
		if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "text/html; charset=utf-8" {
			t.Fatalf("unexpected storefront response for %s: %d %s", path, rec.Code, rec.Header())
		}
		body := rec.Body.String()
		requireContains(t, body, "<title>Satoshi&#39;s Corner</title>", "Coffee &lt;script&gt;", "lightning:LNURL1COFFEE", "Donation", "lightning:LNURL1DONATION")
		for _, excluded := range []string{"<script>", "Hidden coffee", "Private wallet coffee", "LNURL1HIDDEN", "LNURL1PRIVATE"} {
			if strings.Contains(body, excluded) {
				t.Errorf("storefront %s contains %q", path, excluded)
			}
		}
		if rec.Header().Get("Content-Security-Policy") == "" || rec.Header().Get("Referrer-Policy") != "no-referrer" {
			t.Fatal("storefront security headers are missing")
		}
	}

	for _, path := range []string{"/lnurl/cafe/store", "/lnur/cafe/store"} {
		rec := storefrontRequest(handler, path)
		requireContains(t, rec.Body.String(), "<title>Satoshi&#39;s Café</title>", "Coffee &lt;script&gt;", "lightning:LNURL1COFFEE")
		if strings.Contains(rec.Body.String(), "Donation") {
			t.Fatalf("group storefront %s contains another group's product", path)
		}
	}
	rec := storefrontRequest(handler, "/lnurl/support/store")
	requireContains(t, rec.Body.String(), "<title>Support Our Work</title>", "Donation")
	if strings.Contains(rec.Body.String(), "Coffee") {
		t.Fatal("support storefront contains café products")
	}

	for _, path := range []string{"/lnurl/other/store", "/lnurl/coffee/store"} {
		if rec := storefrontRequest(handler, path); rec.Code != http.StatusNotFound {
			t.Fatalf("storefront %s returned %d; want 404", path, rec.Code)
		}
	}
}

func TestStorefrontFiatEstimate(t *testing.T) {
	api, handler := newTestAPI(t, &fakeWallet{})
	api.cfg.Wallets = map[string]WalletConfig{"shop": {WebUI: true}}
	api.cfg.WebUITemplateFile = "../../webui/store.html"
	api.cfg.Products = map[string]Product{
		"coffee": {Description: "Coffee", Currency: "EUR", Price: 350, Wallet: "shop"},
	}
	api.cfg.EncodedLNURLs = map[string]string{"coffee": "lightning:LNURL1COFFEE"}

	requireContains(t, storefrontRequest(handler, "/lnurl/store").Body.String(),
		`<a href="lightning:LNURL1COFFEE">`, "5000 sats", "€ 3.50")
	api.rates = fixedRates{err: errors.New("stale exchange rate")}
	body := storefrontRequest(handler, "/lnurl/store").Body.String()
	requireContains(t, body, "Sats estimate unavailable", "€ 3.50")
	if strings.Contains(body, "5000 sats") {
		t.Fatal("storefront displayed a stale sats estimate")
	}
}

func TestStorefrontHidesConfiguredGroupNames(t *testing.T) {
	api, handler := newTestAPI(t, &fakeWallet{})
	api.cfg.Wallets = map[string]WalletConfig{"shop": {WebUI: true}}
	api.cfg.WebUIStores = map[string]WebUIStoreConfig{"cafe": {HideGroupName: true}}
	api.cfg.WebUITemplateFile = "../../webui/store.html"
	api.cfg.Products = map[string]Product{
		"cafe/coffee":      {Description: "Coffee", Currency: "EUR", Price: 350, Wallet: "shop"},
		"support/donation": {Description: "Donation", MinSats: 21, MaxSats: 1000, Wallet: "shop"},
	}
	api.cfg.EncodedLNURLs = map[string]string{
		"cafe/coffee": "lightning:LNURL1COFFEE", "support/donation": "lightning:LNURL1DONATION",
	}

	for _, path := range []string{"/lnurl/store", "/lnurl/cafe/store"} {
		body := storefrontRequest(handler, path).Body.String()
		requireContains(t, body, "Coffee")
		if strings.Contains(body, "<h2>cafe</h2>") {
			t.Errorf("storefront %s contains a hidden group heading", path)
		}
	}
	requireContains(t, storefrontRequest(handler, "/lnurl/store").Body.String(), "<h2>support</h2>")
	requireContains(t, storefrontRequest(handler, "/lnurl/support/store").Body.String(), "<h2>support</h2>")
}

func TestStorefrontProductImage(t *testing.T) {
	api, handler := newTestAPI(t, &fakeWallet{})
	api.cfg.Wallets = map[string]WalletConfig{"shop": {WebUI: true}}
	api.cfg.WebUITemplateFile = "../../webui/store.html"
	path := filepath.Join(t.TempDir(), "coffee.png")
	pngHeader := "\x89PNG\r\n\x1a\n"
	writeStorefrontAsset(t, path, pngHeader)
	api.cfg.Products = map[string]Product{
		"cafe/coffee": {Description: "Coffee", MinSats: 5000, MaxSats: 5000, Wallet: "shop", ImageFile: path},
	}
	api.cfg.EncodedLNURLs = map[string]string{"cafe/coffee": "lightning:LNURL1COFFEE"}

	imageURL := "/webui/product-image?product=cafe%2Fcoffee"
	requireContains(t, storefrontRequest(handler, "/lnurl/store").Body.String(), `src="`+imageURL+`"`)
	rec := storefrontRequest(handler, imageURL)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/png" || rec.Body.String() != pngHeader {
		t.Fatalf("unexpected image response: %d %v", rec.Code, rec.Header())
	}
	if rec := storefrontRequest(handler, "/webui/product-image?product="+path); rec.Code != http.StatusNotFound {
		t.Fatalf("image lookup by path returned %d; want 404", rec.Code)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	body := storefrontRequest(handler, "/lnurl/store").Body.String()
	requireContains(t, body, "lightning:LNURL1COFFEE")
	if strings.Contains(body, "<img") || strings.Contains(body, "has-product-image") {
		t.Fatal("storefront rendered an image for a missing file")
	}
}

func TestStorefrontDisabled(t *testing.T) {
	_, handler := newTestAPI(t, &fakeWallet{})
	for _, path := range []string{"/lnurl/store", "/lnur/store"} {
		if rec := storefrontRequest(handler, path); rec.Code != http.StatusNotFound {
			t.Fatalf("disabled storefront %s returned %d; want 404", path, rec.Code)
		}
	}
}

func TestStorefrontUsesMountedTemplateAndCSS(t *testing.T) {
	api, handler := newTestAPI(t, &fakeWallet{})
	api.cfg.Wallets = map[string]WalletConfig{"shop": {WebUI: true}}
	api.cfg.EncodedLNURLs = map[string]string{"coffee": "lightning:LNURL1COFFEE"}
	dir := t.TempDir()
	api.cfg.WebUITemplateFile = filepath.Join(dir, "store.html")
	api.cfg.WebUICSSFile = filepath.Join(dir, "store.css")
	writeStorefrontAsset(t, api.cfg.WebUITemplateFile, `<h1>First {{.Title}}</h1>`)
	writeStorefrontAsset(t, api.cfg.WebUICSSFile, `body { color: red; }`)

	rec := storefrontRequest(handler, "/lnurl/store")
	requireContains(t, rec.Body.String(), "<h1>First Lightning store</h1>")
	css := storefrontRequest(handler, "/webui/store.css")
	if css.Header().Get("Content-Type") != "text/css; charset=utf-8" {
		t.Fatalf("unexpected CSS content type: %s", css.Header().Get("Content-Type"))
	}
	requireContains(t, css.Body.String(), "color: red")

	writeStorefrontAsset(t, api.cfg.WebUITemplateFile, `<h1>Updated {{.Title}}</h1>`)
	writeStorefrontAsset(t, api.cfg.WebUICSSFile, `body { color: blue; }`)
	requireContains(t, storefrontRequest(handler, "/lnurl/store").Body.String(), "<h1>Updated Lightning store</h1>")
	requireContains(t, storefrontRequest(handler, "/webui/store.css").Body.String(), "color: blue")

	writeStorefrontAsset(t, api.cfg.WebUITemplateFile, `{{invalid`)
	if rec := storefrontRequest(handler, "/lnurl/store"); rec.Code != http.StatusInternalServerError {
		t.Fatalf("invalid template returned %d; want 500", rec.Code)
	}
	if err := os.Remove(api.cfg.WebUICSSFile); err != nil {
		t.Fatal(err)
	}
	if rec := storefrontRequest(handler, "/webui/store.css"); rec.Code != http.StatusInternalServerError {
		t.Fatalf("missing CSS returned %d; want 500", rec.Code)
	}
}

func TestStorefrontGroupAssetOverrides(t *testing.T) {
	api, handler := newTestAPI(t, &fakeWallet{})
	api.cfg.Wallets = map[string]WalletConfig{"shop": {WebUI: true}}
	api.cfg.Products = map[string]Product{
		"cafe/coffee":      {Description: "Coffee", Currency: "EUR", Price: 350, Wallet: "shop"},
		"support/donation": {Description: "Donation", MinSats: 21, MaxSats: 1000, Wallet: "shop"},
	}
	api.cfg.EncodedLNURLs = map[string]string{
		"cafe/coffee": "lightning:LNURL1COFFEE", "support/donation": "lightning:LNURL1DONATION",
	}
	dir := t.TempDir()
	api.cfg.WebUITemplateFile = filepath.Join(dir, "default.html")
	api.cfg.WebUICSSFile = filepath.Join(dir, "default.css")
	writeStorefrontAsset(t, api.cfg.WebUITemplateFile, `<link rel="stylesheet" href="{{.Stylesheet}}"><h1>Default {{.Title}}</h1>`)
	writeStorefrontAsset(t, api.cfg.WebUICSSFile, `body { color: black; }`)
	cafeTemplate := filepath.Join(dir, "cafe.html")
	cafeCSS := filepath.Join(dir, "cafe.css")
	writeStorefrontAsset(t, cafeTemplate, `<link rel="stylesheet" href="{{.Stylesheet}}"><h1>Café {{.Title}}</h1>`)
	writeStorefrontAsset(t, cafeCSS, `body { color: orange; }`)
	api.cfg.WebUIStores = map[string]WebUIStoreConfig{
		"cafe": {Title: "Coffee Shop", TemplateFile: cafeTemplate, CSSFile: cafeCSS},
	}

	cafe := storefrontRequest(handler, "/lnurl/cafe/store")
	requireContains(t, cafe.Body.String(), "<h1>Café Coffee Shop</h1>", `href="/webui/cafe/store.css"`)
	requireContains(t, storefrontRequest(handler, "/webui/cafe/store.css").Body.String(), "color: orange")
	support := storefrontRequest(handler, "/lnurl/support/store")
	requireContains(t, support.Body.String(), "<h1>Default support · Lightning store</h1>", `href="/webui/support/store.css"`)
	requireContains(t, storefrontRequest(handler, "/webui/support/store.css").Body.String(), "color: black")
}

func writeStorefrontAsset(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestStorefrontPriceFormatting(t *testing.T) {
	for _, tt := range []struct {
		name    string
		product Product
		want    string
	}{
		{name: "euros", product: Product{Currency: "EUR", Price: 350}, want: "€ 3.50"},
		{name: "yen", product: Product{Currency: "JPY", Price: 100}, want: "JP¥ 100"},
		{name: "donation range", product: Product{MinSats: 21, MaxSats: 1000000}, want: "21–1000000 sats"},
		{name: "fixed donation", product: Product{MinSats: 21, MaxSats: 21}, want: "21 sats"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := storefrontPrice(tt.product); got != tt.want {
				t.Fatalf("storefrontPrice() = %q; want %q", got, tt.want)
			}
		})
	}
}

func storefrontRequest(handler http.Handler, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

func requireContains(t *testing.T, body string, values ...string) {
	t.Helper()
	for _, value := range values {
		if !strings.Contains(body, value) {
			t.Errorf("response does not contain %q: %s", value, body)
		}
	}
}
