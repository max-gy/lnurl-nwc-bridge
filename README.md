# lnurl-nwc-bridge

A small Go service that exposes LNURL-pay endpoints and obtains Lightning
invoices through Nostr Wallet Connect (NWC). It is designed for static product
links with fiat-denominated prices and a separately operated Lightning backend.

The service requests and looks up invoices; it does not send payments or manage
wallet recovery material.

## Features

- Static LNURL-pay product endpoints, short-lived BTC/fiat quotes, and
  variable-amount donations.
- Multiple receiving wallets through restricted NWC connections.
- NIP-44 support, with optional legacy NIP-04 compatibility.
- Invoice amount, metadata, network, signature, and expiry validation.
- Persistent quote state using embedded bbolt storage.
- Payment-status, liveness, and readiness endpoints.
- Optional dependency-free HTML storefronts with clickable Lightning payment cards.
- Request limits and bounded quote storage.

## How it works

```mermaid
flowchart LR
    A[LNURL client] --> B[lnurl-nwc-bridge]
    B <-->|Encrypted NWC| R[Nostr relay]
    R <-->|Encrypted NWC| L[Lightning backend]
```

The Lightning backend initiates its own outbound relay connection. The bridge
does not require inbound access to that backend.

## Configuration

See [config.example.json](config.example.json) for the available settings. The
default configuration path is `/etc/lnurl-api/config.json`; another path can be
selected with `-config`.

Set `products_file` to a JSON object whose outer keys are logical groups and
whose nested keys are product IDs; see
[products.example.json](products.example.json). These become stable
`/lnurl/{group}/{product}` endpoints, independent of the receiving wallet.
Each definition specifies a description, a configured
receiving wallet, and either an uppercase ISO 4217 `currency` and
minor-unit `price` or `min_sats` and `max_sats` for a payer-selected amount such
as a donation. For example, `100` means €1.00 with `EUR`, $1.00 with `USD`, or
¥100 with `JPY`.
Restart the service after changing products. Inline `products` in the main
configuration remains supported for compatibility as ungrouped
`/lnurl/{product}` endpoints, but cannot be combined with `products_file`.

Set `"webui": true` on a wallet to include its products in the HTML storefront.
Products are visible by default; set `"hidden": true` on an individual product
to omit it from the storefront without disabling its LNURL endpoint. The
storefront uses the precomputed `lightning:LNURL...` payment links and does not
create quotes or contact wallets when the page loads. Fiat-priced items display
an estimated sats amount alongside the fiat price. The default storefront
refreshes fiat-to-sats estimates every 30 seconds while the tab is visible,
without reloading the page. Storefront and checkout both reject rates older than
`rate_max_age_seconds`; if no fresh rate is available, the storefront shows
the fiat price without an estimate. Checkout calculates the final sats amount
at quote time. Sats-priced items show their configured amount or range. Set the top-level
`webui_title` to name the combined store; it defaults to `Lightning store`.
Each product group is a separate storefront at `/lnurl/{group}/store` (also
available as `/lnur/{group}/store`). Give it a distinct name with
`"webui_stores": {"cafe": {"title": "Satoshi's Café"}}`; without an override,
its title is `{group} · {webui_title}`. Products belong to the group containing
them in `products.json`, so different groups can present entirely different
catalogs. Set `"hide_group_name": true` in a group's `webui_stores` entry to
omit its group heading from both its own storefront and the combined storefront;
the heading is shown by default. Restart the service after changing titles,
group-name visibility, or products.

Customize [webui/store.html](webui/store.html) and
[webui/store.css](webui/store.css), then mount them read-only at the paths in
`webui_template_file` and `webui_css_file`. The defaults are
`/etc/lnurl-api/webui/store.html` and `/etc/lnurl-api/webui/store.css`.
The template uses Go's `html/template` syntax and receives `Title`, `Stylesheet`,
and `Groups`; each group has `Name` and `Products`, with `ID`, `Description`, `Price`,
`Sats`, and `LNURL`. Use `<link rel="stylesheet" href="{{.Stylesheet}}">` to select the
correct stylesheet automatically. The global stylesheet is served at
`/webui/store.css`; group stylesheets use `/webui/{group}/store.css`.

Set `"image_file": "/etc/lnurl-api/webui/images/espresso.webp"` on a product
to use a local PNG, JPEG, GIF, or WebP as its card artwork. Use an absolute
path inside the running container and mount the image or directory read-only.
Restart the service after changing the product configuration.

Cards without `image_file`, or whose image file is missing, show the translucent beer-bottle outline. Override
that placeholder in your stylesheet with a data URL, or remove it with `none`:

```css
[data-product="cafe/espresso"] {
  --card-image: none;
}
```

Use the product ID for ungrouped products and `group/product` for grouped
products. The storefront permits same-origin and embedded `data:` images.

A group can override either asset independently:

```json
"webui_stores": {
  "cafe": {
    "title": "Satoshi's Café",
    "template_file": "/etc/lnurl-api/webui/cafe.html",
    "css_file": "/etc/lnurl-api/webui/cafe.css"
  }
}
```

Mount every configured file read-only. Omitted group paths inherit the global
assets. All files are read on each request, so edits take effect without a
restart. Missing or invalid templates return an error; there is no embedded
fallback.

NWC pairing URIs are credentials. Configure them through separate secret files,
not directly in the JSON configuration, environment variables, or source
control. Restrict connections to the operations the service requires:
`make_invoice` and `lookup_invoice`.

New invoice requests include the product description as a memo alongside the
required LNURL metadata hash. The wallet provider decides whether to display
the memo. Existing payment links do not change.

Production deployments should use HTTPS and secure `wss://` relay connections.
The service listens on port `8080` by default and stores its database at the
configured `db_path`.

## HTTP endpoints

| Endpoint | Purpose |
| --- | --- |
| `GET /lnurl/{product}` | Return metadata for an ungrouped product |
| `GET /lnurl/{group}/{product}` | Return metadata for a grouped product |
| `GET /lnurl/{product}/encoded` | Return the precomputed `lightning:LNURL...` value |
| `GET /lnurl/{group}/{product}/encoded` | Return a grouped product's encoded LNURL |
| `GET /lnurl/store` | Show all visible products whose wallets have `webui` enabled |
| `GET /lnurl/{group}/store` | Show visible, web-enabled products in one group |
| `GET /lnur/store` | Alias for the global storefront |
| `GET /lnur/{group}/store` | Alias for a group storefront |
| `GET /webui/store.css` | Serve the global storefront stylesheet |
| `GET /webui/{group}/store.css` | Serve a group storefront's stylesheet |
| `GET /quote/{id}?amount=...` | Request the invoice for a quote |
| `GET /quote/{id}/status` | Return limited payment status |
| `GET /healthz` | Process liveness |
| `GET /readyz` | NWC connection and capability readiness |

Storefront routes return `404` when no visible products have `webui` enabled.
Encoded LNURLs are computed once during startup and served with immutable
caching; they do not create quotes or contact wallets. Amounts in callbacks are
millisatoshis. Quote IDs are unpredictable bearer
capabilities for their limited callback and status operations; do not publish
or log them unnecessarily.

## Build and test

Requires Go 1.26.11 or newer.

```sh
go test -race ./...
go vet ./...
go build -o lnurl-api ./cmd/lnurl-api
```

A Dockerfile is included for container builds. The runtime uses UID/GID
`10001:10001`; its configuration and secret files should be read-only, while
the database directory must be writable and persistent.

## Operational notes

- Run only one process against a bbolt database.
- Back up configuration and persistent state securely.
- Keep wallet administrator credentials and recovery seeds elsewhere.
- Test compatibility with the selected NWC provider, relay, and wallets before
  handling real payments.
- This project has automated tests but no independent security audit.

## Contributing

Keep changes focused and run `gofmt`, `go test -race ./...`, and `go vet ./...`.
Never include live credentials, private payment information, or production
databases in issues, tests, or examples. Use private vulnerability reporting
for unpatched security issues when available.

## License

MIT; see [LICENSE](LICENSE).

## Protocol references

- [LNURL-pay](https://github.com/lnurl/luds/blob/luds/06.md)
- [Nostr Wallet Connect](https://github.com/nostr-protocol/nips/blob/master/47.md)
- [LNbits NWC Provider](https://docs.lnbits.com/extensions/nwcprovider/)
