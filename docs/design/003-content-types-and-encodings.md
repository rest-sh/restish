# Content Types And Encodings

## Summary

Restish v2 uses a registry-driven model for request and response body handling.
Content types describe how to marshal and unmarshal structured values, while
encodings describe how to transparently decompress compressed responses.

This keeps body handling extensible without scattering format-specific logic
throughout the CLI pipeline.

## Goals

- support multiple structured body formats for both requests and responses
- generate predictable `Accept` and `Accept-Encoding` headers
- decode responses into a stable internal value model
- preserve raw bytes when decoding is not appropriate
- keep body serialization separate from wire-level content encoding

## Non-Goals

- assuming JSON is the only structured format worth negotiating
- coercing unknown binary payloads into lossy text
- treating content negotiation as an opaque implementation detail users cannot
  reason about

## Two Registries

The core model is two registries:

- content types for marshaling and unmarshaling body values
- encodings for transparent response decompression

A content-type entry defines:

- a short CLI-facing name like `json` or `yaml`
- one or more MIME types
- optional suffix matches such as `+json`
- a quality value for `Accept` header generation
- marshal behavior
- unmarshal behavior

An encoding entry defines:

- the encoding token like `gzip` or `br`
- a quality value for `Accept-Encoding`
- a decompressor

## Request/Response Flow

The pipeline is:

1. build a logical request body value
2. serialize it using the selected content type
3. send it with the negotiated or explicit `Content-Type`
4. decompress the response if `Content-Encoding` applies
5. decode the response using the selected or detected content type
6. normalize the decoded value for filtering and formatting

Keeping decompression separate from content decoding is important because those
are different concerns with different registries and fallback rules.

## Built-In Content Types

The built-in registry currently includes at least:

- `json`
- `yaml`
- `cbor`
- `msgpack`
- `ion`
- `ndjson`
- `form`
- `multipart`
- `text`
- `binary`

Built-in encodings include:

- `br`
- `gzip`
- `deflate`

Each built-in encoding must be a real decompressor, not only an advertised
token. Responses encoded with Brotli, gzip, or deflate should decode to the
same logical body shape as the uncompressed response before content-type
selection, filtering, or output formatting runs.

## Media-Type Matching Rules

Media-type matching must handle:

- exact MIME types
- wildcard fallbacks such as `text/*`
- structured suffixes such as `+json`, `+yaml`, `+cbor`, `+msgpack`, and `+ion`

Structured suffix support is essential for common API responses such as:

- `application/problem+json`
- `application/hal+json`
- `application/vnd.api+json`
- `application/ld+json`

These are part of normal API usage, not rare edge cases.

## Selection Algorithm

Response decoder selection should follow a stable order:

1. exact MIME-type match
2. structured-suffix match such as `+json`
3. wildcard fallback such as `text/*`
4. unknown-content fallback rules

The important design point is determinism. The selected decoder should not
depend on incidental registration order in ways users cannot reason about.

If multiple entries could match within the same tier, the implementation should
apply a stable tie-break order:

1. higher explicit specificity over lower specificity
2. built-in exact registration order only when two handlers are intentionally
   aliases for the same wire format
3. later registration wins for an equivalent MIME key

The last rule is intentional. Users may install a plugin specifically to replace
the default behavior for a media type. Restish should make that override
mechanism explicit and deterministic rather than treating it as an accidental
registration collision. Override semantics do not change the tier order:
structured suffixes still win over wildcard fallbacks, so a response such as
`text/example+json` is decoded by the JSON family unless an exact handler for
that MIME type is registered.

## Request Content-Type Selection

Request serialization needs an equally explicit selection model. The planner
must determine both the logical body family and the concrete wire header.

Conceptually, request body handling proceeds as follows:

1. determine whether the command invocation produced a body at all
2. determine whether the user explicitly selected a content type
3. if explicit, resolve that name or MIME type through the registry
4. otherwise infer a logical content type from the body source:
   - shorthand/object/array structured values default to a structured encoder
   - raw text input defaults to text when no structured parse occurred
   - whole-body `@file` or stream passthrough may preserve raw bytes instead
     of re-encoding
5. ask the selected encoder for the concrete wire `Content-Type`
6. serialize the body and attach the final header

The key rule is that body shape and body source both matter. A pipeline that
received raw bytes from stdin or whole-body `@file` input should not silently
reinterpret them as JSON just because JSON is the most common format in the
registry. For textual wire formats such as XML and NDJSON/JSON Lines, raw
string and whole-file input is preserved with the declared `Content-Type`.

## Unknown Content Types

When Restish does not recognize a response content type, it must preserve the
payload safely.

The design rule is:

- printable text-like unknown payloads may be surfaced as text
- otherwise unknown payloads remain raw bytes

Unknown binary must not be coerced to a Go `string`, because that corrupts the
payload and creates misleading later output.

The printable-text decision should be based on body inspection after transport
decoding, not on optimistic assumptions from missing or incorrect server
metadata. If Restish cannot classify the body confidently as text, it should
prefer the raw-bytes path.

## Missing Or Invalid Content-Type Headers

Servers do not always send correct `Content-Type` headers. The decoding model
must therefore define behavior for:

- no `Content-Type` header at all
- malformed `Content-Type` values
- mismatched headers such as binary content labeled `application/json`

The preferred behavior is:

1. attempt header parsing
2. if parsing fails, record the parse issue for diagnostics
3. fall back to unknown-content rules rather than guessing a structured format
4. if parsing succeeds but the selected decoder fails, surface the decoder error
   rather than silently retrying unrelated formats

This keeps decoding failures explainable and avoids accidental format probing
that could hide server-side bugs.

## Normalization Rules

Decoded structured values are normalized into JSON-safe structures so
downstream filtering and formatting stay stable across different wire formats.

The normalized representation should preserve:

- object and array shape
- numeric values as faithfully as practical
- raw bytes where structured decoding did not apply

Normalization is for interoperability, not for hiding the difference between
text, structured values, and raw binary.

## Accept Negotiation

Restish should generate a useful `Accept` header based on registered content
types and their quality values.

That ordering is user-visible and can affect what servers return. The default
ordering should favor broadly interoperable, text-friendly structured formats
before compact binary structured formats such as CBOR, MessagePack, and Ion.
JSON and vendor JSON should be the strongest default preference; NDJSON and
YAML should remain preferred over binary structured formats without tying JSON.
Binary formats remain first-class decoding and output targets, but binary
response negotiation should be opt-in through an explicit `Accept` header, an
API profile, or an endpoint that only returns that format. Separately, users can
still emit a binary structured document from any decoded response with an
explicit output format such as `-o cbor`.

This is deliberately independent of whether stdout is a TTY. Varying
server-side negotiation based on redirection would make the same command ask
for different representations depending on the shell plumbing around it. The
more predictable model is: default negotiation asks for the representation most
likely to work everywhere; output selection decides whether Restish preserves
the original body bytes or decodes and re-renders them.

The negotiation algorithm is:

1. gather all registered MIME types
2. include suffix-driven families only through their concrete MIME registrations
3. sort by descending quality
4. preserve stable ordering among equal-quality entries
5. append a low-priority `*/*` fallback unless already registered
6. emit the resulting header

Implementations should also deduplicate equivalent MIME types after
normalization. If multiple registrations resolve to the same canonical media
type, header generation should advertise only the effective registration after
the later-registration-wins override rule has been applied.

A representative built-in header conceptually looks like the following. The
exact list may grow as built-in aliases are added, but the quality order and
deduplication rules remain stable:

```text
application/json;q=0.9, application/x-ndjson;q=0.8, application/ndjson;q=0.8, application/jsonl;q=0.8, application/jsonlines;q=0.8, application/yaml;q=0.8, application/x-yaml;q=0.8, text/yaml;q=0.8, text/x-yaml;q=0.8, application/cbor;q=0.6, application/msgpack;q=0.6, application/x-msgpack;q=0.6, application/vnd.msgpack;q=0.6, application/ion;q=0.6, text/ion;q=0.6, application/x-www-form-urlencoded;q=0.3, multipart/form-data;q=0.3, application/xml;q=0.2, text/xml;q=0.2, text/event-stream;q=0.2, text/plain;q=0.2, text/*;q=0.2, application/octet-stream;q=0.1, */*;q=0.1
```

Quality ordering should be stable and deliberate. It is part of the CLI's
product contract because generated commands, generic requests, verbose output,
and server behavior all expose it.

Restish should not advertise suffix forms like `application/*+json` unless the
runtime has an explicit reason to do so. Accept generation is based on concrete
formats the client is prepared to decode, not speculative wildcard families.
The final `*/*` entry is a compatibility and generic-HTTP fallback for servers
that only emit media types Restish has not registered yet, such as XML-only
metadata endpoints. Explicit user `Accept` headers still replace the generated
header exactly.

## Accept-Encoding Negotiation

`Accept-Encoding` is generated from the encoding registry and should only
advertise encodings Restish can actually decode.

The generation rule is parallel to content negotiation:

1. gather supported encodings
2. sort by descending quality
3. emit the resulting header

Example:

```text
br, gzip, deflate
```

If an operator explicitly overrides `Accept-Encoding`, Restish should treat that
as a complete override. The registry still governs what the client can decode,
but automatic header synthesis must not fight explicit user input. Design 029
owns the request-pipeline rule that explicit request headers replace generated
headers.

`text/event-stream` may be registered in the content registry so Restish can
recognize and advertise the wire media type. Streaming behavior itself is owned
by design 012; the normal text decoder is only the fallback for body decode
paths that are not planned as streams.

## Multipart And Dynamic Content Types

Some request encoders need to compute the real wire content type at runtime.
`multipart/form-data` is the main example because the boundary is generated per
request.

This is why the design distinguishes:

- logical content-type family
- concrete wire `Content-Type` value

The request-construction layer should treat those as related but not identical
concepts.

The same rule applies to any encoder whose final wire header includes generated
parameters. The logical content family drives body construction, while the
concrete header is produced late enough to include runtime-generated values.

## Form And Multipart Request Semantics

OpenAPI-generated commands and generic HTTP commands share the same form
encoders.

For `application/x-www-form-urlencoded`, object values are encoded as field
names and scalar values. Nested object fields use stable bracketed keys such as
`metadata[color]`, and arrays are represented by repeated values such as
`tags[]=red&tags[]=blue` unless a more specific OpenAPI parameter serialization
rule owns the location.

For `multipart/form-data`, scalar fields become text parts and file or binary
values become file parts. Array file fields are represented by repeated parts
with the same field name, because that is what common multipart APIs expect for
multi-file uploads. Generated OpenAPI commands pass `encoding.contentType`
metadata into the multipart encoder so individual parts can carry the media
type declared by the spec. Generic multipart commands can set the same per-part
`Content-Type` with a curl-style `;type=<media-type>` suffix on a file
reference (for example `file: @payload.json;type=application/json`). The
suffix is recognized only on unescaped `@` references and only when it parses
as a media type, so text fields that happen to contain `;type=` are sent
unchanged and a malformed suffix cannot reach a part header. An inline
`;type=` overrides OpenAPI `encoding.contentType` for that part when both are
present. A scalar string
beginning with `@` is an explicit multipart file reference; missing files and
directories fail before the request is sent. A scalar string beginning with
`@@` escapes this behavior and sends a literal text value beginning with `@`.

For `application/octet-stream` and other binary request media, Restish preserves
raw bytes from files or stdin rather than re-encoding them as structured text.
When stdout is not a terminal and no explicit filter, metadata shortcut,
pagination collection, or output format is set, responses default to body-byte
passthrough and bypass response middleware. This includes structured formats
such as JSON and CBOR as well as `image/*`, `application/octet-stream`,
`application/zip`, text, and unknown payloads.

## Compression And Body Limits

Transport decompression happens before content decoding, which means the body
classification logic operates on the decompressed bytes. This implies:

- decompression errors are transport-level failures, not decoder failures
- body size limits, if configured, should specify whether they apply before or
  after decompression
- downstream decoders should not need to understand gzip, br, or deflate at all

That separation is important for correctness and for clean responsibility
boundaries in the request pipeline.

## Streaming Reuse

The same registry model should be reusable in streaming contexts, but with a
different execution shape:

- whole-document decoders consume a complete response body
- stream decoders consume framed items or incremental events
- unknown-content fallbacks still preserve bytes or text without inventing
  structure

NDJSON/JSONL is both a registered content type and a streaming classification
input. As a bounded body, Restish can decode `application/x-ndjson`,
`application/ndjson`, `application/jsonl`, and `application/jsonlines` into a
JSON-safe array of records. As a stream, Restish should consume the same media
types one line at a time and render each record as it arrives.

This document therefore defines the registry contract and the concrete media
types Restish advertises, while design 012 defines how stream-oriented
consumers invoke that contract incrementally.

## Examples

A call like:

```bash
restish post https://api.example.com/items -c yaml name: Alice
```

builds a structured body value first:

```json
{
  "name": "Alice"
}
```

and then encodes it as YAML before sending it with the correct `Content-Type`.

A compressed JSON response like:

```http
Content-Type: application/json
Content-Encoding: gzip
```

is decompressed before JSON decoding, so downstream code receives the same kind
of decoded structured value it would have received from an uncompressed JSON
response.

For `multipart/form-data`, the content type is concrete at runtime, for example:

```text
multipart/form-data; boundary=----restish123
```

## Alternatives Considered

### Hard-Code JSON Everywhere

Too limiting for a tool intended to interoperate with real APIs.

### Mix Encoding And Content-Type Handling Together

Compression and body serialization are related on the wire but are distinct
design concerns.

### Return Decoder-Native Map Types Unchanged

Too much downstream complexity for filters and formatters.

## Relationship To Other Designs

- Design 008 relies on this model for request-body encoding.
- Design 034 defines the OpenAPI media-type cases that generated commands map
  into this registry.
- Design 009 relies on this model for response normalization.
- Design 012 relies on this model for stream item decoding where applicable.
- Design 030 relies on this model not to corrupt binary payloads.
