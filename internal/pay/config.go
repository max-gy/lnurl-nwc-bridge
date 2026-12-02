package pay

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/btcsuite/btcd/btcutil/bech32"
	"golang.org/x/text/currency"
)

type WalletConfig struct {
	URIFile          string `json:"nwc_uri_file"`
	AllowLegacyNIP04 bool   `json:"allow_legacy_nip04"`
	WebUI            bool   `json:"webui"`
}

type WebUIStoreConfig struct {
	Title         string `json:"title"`
	HideGroupName bool   `json:"hide_group_name"`
	TemplateFile  string `json:"template_file"`
	CSSFile       string `json:"css_file"`
}

type Product struct {
	ImageFile   string `json:"image_file,omitempty"`
	Description string `json:"description"`
	Currency    string `json:"currency,omitempty"`
	Price       int64  `json:"price,omitempty"`
	MinSats     int64  `json:"min_sats,omitempty"`
	MaxSats     int64  `json:"max_sats,omitempty"`
	Wallet      string `json:"wallet"`
	Hidden      bool   `json:"hidden,omitempty"`
}

type Config struct {
	Listen                string                      `json:"listen"`
	PublicURL             string                      `json:"public_url"`
	DBPath                string                      `json:"db_path"`
	Network               string                      `json:"network"`
	QuoteTTLSeconds       int                         `json:"quote_ttl_seconds"`
	InvoiceTTLSeconds     int                         `json:"invoice_ttl_seconds"`
	RequestTimeoutSeconds int                         `json:"request_timeout_seconds"`
	RateMaxAgeSeconds     int                         `json:"rate_max_age_seconds"`
	RequestsPerSecond     float64                     `json:"requests_per_second"`
	Burst                 int                         `json:"burst"`
	MaxQuotes             int                         `json:"max_quotes"`
	Wallets               map[string]WalletConfig     `json:"wallets"`
	ProductsFile          string                      `json:"products_file"`
	WebUITitle            string                      `json:"webui_title"`
	WebUIStores           map[string]WebUIStoreConfig `json:"webui_stores"`
	WebUITemplateFile     string                      `json:"webui_template_file"`
	WebUICSSFile          string                      `json:"webui_css_file"`
	Products              map[string]Product          `json:"products"`
	EncodedLNURLs         map[string]string           `json:"-"`
}

var identifier = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

func LoadConfig(path string) (Config, error) {
	cfg := Config{
		Listen: ":8080", Network: "mainnet",
		QuoteTTLSeconds: 120, InvoiceTTLSeconds: 300, RequestTimeoutSeconds: 15,
		RateMaxAgeSeconds: 120, RequestsPerSecond: 5, Burst: 20, MaxQuotes: 10000,
		WebUITitle:        "Lightning store",
		WebUITemplateFile: "/etc/lnurl-api/webui/store.html",
		WebUICSSFile:      "/etc/lnurl-api/webui/store.css",
	}
	f, err := os.Open(path)
	if err != nil {
		return cfg, fmt.Errorf("open configuration: %w", err)
	}
	defer f.Close()
	d := json.NewDecoder(io.LimitReader(f, 1<<20))
	d.DisallowUnknownFields()
	if err := d.Decode(&cfg); err != nil {
		return cfg, fmt.Errorf("decode configuration: %w", err)
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return cfg, errors.New("configuration must contain exactly one JSON object")
	}
	if cfg.ProductsFile != "" {
		if cfg.Products != nil {
			return cfg, errors.New("products_file and inline products are mutually exclusive")
		}
		products, err := loadProducts(cfg.ProductsFile)
		if err != nil {
			return cfg, err
		}
		cfg.Products = products
	}
	if err := cfg.Validate(); err != nil {
		return cfg, err
	}
	cfg.EncodedLNURLs = make(map[string]string, len(cfg.Products))
	for id := range cfg.Products {
		data, err := bech32.ConvertBits([]byte(strings.TrimSuffix(cfg.PublicURL, "/")+"/lnurl/"+id), 8, 5, true)
		if err != nil {
			return cfg, fmt.Errorf("encode product LNURL: %w", err)
		}
		encoded, err := bech32.Encode("lnurl", data)
		if err != nil {
			return cfg, fmt.Errorf("encode product LNURL: %w", err)
		}
		cfg.EncodedLNURLs[id] = "lightning:" + strings.ToUpper(encoded)
	}
	return cfg, nil
}

func loadProducts(path string) (map[string]Product, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open products file: %w", err)
	}
	defer f.Close()
	var groups map[string]map[string]Product
	d := json.NewDecoder(io.LimitReader(f, 1<<20))
	d.DisallowUnknownFields()
	if err := d.Decode(&groups); err != nil {
		return nil, fmt.Errorf("decode products file: %w", err)
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return nil, errors.New("products file must contain exactly one JSON object")
	}
	products := make(map[string]Product)
	for group, entries := range groups {
		for id, product := range entries {
			key := group + "/" + id
			if _, exists := products[key]; exists {
				return nil, errors.New("duplicate product endpoint")
			}
			products[key] = product
		}
	}
	return products, nil
}

func (c Config) Validate() error {
	u, err := url.Parse(c.PublicURL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("public_url must be an HTTPS origin without credentials, path, query or fragment")
	}
	if _, _, err := net.SplitHostPort(c.Listen); err != nil {
		return errors.New("listen must be a host:port address")
	}
	if c.DBPath == "" {
		return errors.New("db_path is required")
	}
	if c.Network != "mainnet" && c.Network != "testnet" && c.Network != "regtest" && c.Network != "signet" {
		return errors.New("network must be mainnet, testnet, signet or regtest")
	}
	if c.QuoteTTLSeconds < 10 || c.QuoteTTLSeconds > 600 ||
		c.InvoiceTTLSeconds < 30 || c.InvoiceTTLSeconds > 3600 ||
		c.RequestTimeoutSeconds < 1 || c.RequestTimeoutSeconds > 60 ||
		c.RequestTimeoutSeconds >= c.QuoteTTLSeconds ||
		c.RateMaxAgeSeconds < 30 || c.RateMaxAgeSeconds > 600 {
		return errors.New("invalid TTL, rate age or request timeout")
	}
	if c.RequestsPerSecond <= 0 || c.RequestsPerSecond > 1000 || c.Burst < 1 ||
		c.Burst > 10000 || c.MaxQuotes < 1 || c.MaxQuotes > 1000000 {
		return errors.New("invalid request or storage limits")
	}
	if len(c.Products) == 0 || len(c.Wallets) == 0 {
		return errors.New("at least one wallet and product are required")
	}
	for name, w := range c.Wallets {
		if !identifier.MatchString(name) || w.URIFile == "" {
			return errors.New("wallet names must be identifiers and nwc_uri_file is required")
		}
	}
	for group, store := range c.WebUIStores {
		if !identifier.MatchString(group) || group == "store" || len(store.Title) > 200 {
			return errors.New("webui_stores keys must be product groups with titles of at most 200 characters")
		}
	}
	for id, p := range c.Products {
		if p.ImageFile != "" && !filepath.IsAbs(p.ImageFile) {
			return fmt.Errorf("product %s image_file must be an absolute path", id)
		}
		group, productID, grouped := strings.Cut(id, "/")
		if (!grouped && !identifier.MatchString(id)) ||
			(grouped && (!identifier.MatchString(group) || !identifier.MatchString(productID))) ||
			p.Description == "" || len(p.Description) > 1024 {
			return errors.New("invalid product group, identifier or description")
		}
		fixed := p.Currency != "" || p.Price != 0
		variable := p.MinSats > 0 || p.MaxSats > 0
		if fixed == variable {
			return errors.New("product must configure either currency/price or min_sats/max_sats")
		}
		if fixed {
			unit, err := currency.ParseISO(strings.ToUpper(p.Currency))
			if err != nil || unit == currency.XXX || p.Currency != strings.ToUpper(p.Currency) ||
				p.Price < 1 || p.Price > 100000000 || p.MinSats != 0 || p.MaxSats != 0 {
				return errors.New("invalid fixed-price currency or minor-unit price")
			}
		}
		if variable && (p.Currency != "" || p.Price != 0 || p.MinSats < 1 || p.MaxSats < p.MinSats || p.MaxSats > 2100000000000000) {
			return errors.New("invalid variable-amount product limits")
		}
		if _, ok := c.Wallets[p.Wallet]; !ok {
			return fmt.Errorf("product %s references an unknown wallet", id)
		}
	}
	return nil
}

func (c Config) Timeout() time.Duration {
	return time.Duration(c.RequestTimeoutSeconds) * time.Second
}
