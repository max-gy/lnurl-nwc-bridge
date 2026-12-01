package pay

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"html/template"
	"math/big"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/text/currency"
)

type storefrontProduct struct {
	Description string
	Price       string
	Sats        string
	LNURL       template.URL
}

type storefrontGroup struct {
	Name     string
	Products []storefrontProduct
}

type storefrontPage struct {
	ScriptNonce string
	Title       string
	Stylesheet  string
	Groups      []storefrontGroup
}

func (a *API) storefront(w http.ResponseWriter, r *http.Request) {
	group := r.PathValue("group")
	page := storefrontPage{Title: a.storefrontTitle(group), Stylesheet: "/webui/store.css"}
	page.ScriptNonce = rand.Text()
	if group != "" {
		page.Stylesheet = "/webui/" + group + "/store.css"
	}
	groups := make(map[string][]storefrontProduct)
	ctx, cancel := context.WithTimeout(r.Context(), a.cfg.Timeout())
	defer cancel()
	rates := make(map[string]*big.Rat)
	for id, product := range a.cfg.Products {
		productGroup, _, grouped := strings.Cut(id, "/")
		if product.Hidden || !a.cfg.Wallets[product.Wallet].WebUI ||
			(group != "" && (!grouped || productGroup != group)) {
			continue
		}
		lnurl := a.cfg.EncodedLNURLs[id]
		if lnurl == "" {
			continue
		}
		name := ""
		if grouped {
			name = productGroup
		}
		item := storefrontProduct{
			Description: product.Description,
			Price:       storefrontPrice(product),
			LNURL:       template.URL(lnurl),
		}
		if product.Currency == "" {
			item.Sats = item.Price
		} else {
			rate, seen := rates[product.Currency]
			if !seen {
				var err error
				rate, err = a.rates.FiatPerBTC(ctx, product.Currency)
				if err != nil {
					a.log.Warn("Cannot load storefront exchange rate", "currency", product.Currency, "error", err)
					rate = nil
				}
				rates[product.Currency] = rate
			}
			item.Sats = "Sats estimate unavailable"
			if rate != nil {
				msats, err := QuoteMSats(product.Currency, product.Price, rate)
				if err != nil {
					a.log.Warn("Cannot estimate storefront price", "product", id, "error", err)
				} else {
					item.Sats = "≈ " + formatSats(msats/1000) + " sats"
				}
			}
		}
		groups[name] = append(groups[name], item)
	}
	if len(groups) == 0 {
		http.NotFound(w, r)
		return
	}
	for name, products := range groups {
		sort.Slice(products, func(i, j int) bool {
			return products[i].Description < products[j].Description
		})
		displayName := name
		if a.cfg.WebUIStores[name].HideGroupName {
			displayName = ""
		}
		page.Groups = append(page.Groups, storefrontGroup{Name: displayName, Products: products})
	}
	sort.Slice(page.Groups, func(i, j int) bool { return page.Groups[i].Name < page.Groups[j].Name })
	tmpl, err := template.ParseFiles(a.storefrontTemplateFile(group))
	if err != nil {
		a.storefrontError(w, "Cannot load storefront template", err)
		return
	}
	var body bytes.Buffer
	if err := tmpl.Execute(&body, page); err != nil {
		a.storefrontError(w, "Cannot render storefront", err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; script-src 'nonce-"+page.ScriptNonce+"'; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	w.Header().Set("Referrer-Policy", "no-referrer")
	_, _ = body.WriteTo(w)
}

func (a *API) storefrontTitle(group string) string {
	title := a.cfg.WebUITitle
	if title == "" {
		title = "Lightning store"
	}
	if group == "" {
		return title
	}
	if storeTitle := a.cfg.WebUIStores[group].Title; storeTitle != "" {
		return storeTitle
	}
	return group + " · " + title
}

func (a *API) storefrontTemplateFile(group string) string {
	if group != "" && a.cfg.WebUIStores[group].TemplateFile != "" {
		return a.cfg.WebUIStores[group].TemplateFile
	}
	return a.cfg.WebUITemplateFile
}

func (a *API) storefrontCSSFile(group string) string {
	if group != "" && a.cfg.WebUIStores[group].CSSFile != "" {
		return a.cfg.WebUIStores[group].CSSFile
	}
	return a.cfg.WebUICSSFile
}

func (a *API) storefrontCSS(w http.ResponseWriter, r *http.Request) {
	f, err := os.Open(a.storefrontCSSFile(r.PathValue("group")))
	if err != nil {
		a.storefrontError(w, "Cannot open storefront CSS", err)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; base-uri 'none'; frame-ancestors 'none'")
	w.Header().Set("Referrer-Policy", "no-referrer")
	http.ServeContent(w, r, "store.css", time.Time{}, f)
}

func (a *API) storefrontError(w http.ResponseWriter, message string, err error) {
	a.log.Error(message, "error", err)
	http.Error(w, "Storefront assets are unavailable", http.StatusInternalServerError)
}

func storefrontPrice(product Product) string {
	if product.Currency == "" {
		if product.MinSats == product.MaxSats {
			return formatSats(product.MinSats) + " sats"
		}
		return formatSats(product.MinSats) + "–" + formatSats(product.MaxSats) + " sats"
	}
	unit, err := currency.ParseISO(product.Currency)
	if err != nil {
		return product.Currency
	}
	scale, _ := currency.Standard.Rounding(unit)
	amount := float64(product.Price)
	for range scale {
		amount /= 10
	}
	return fmt.Sprintf("%v %s", currency.Symbol(unit), strconv.FormatFloat(amount, 'f', scale, 64))
}

func formatSats(sats int64) string {
	return strconv.FormatInt(sats, 10)
}
