A personal documents server, Coreander indexes the documents (EPUBs and PDFs with no DRM) that it finds in the passed folder, and provides a web interface to search and access them.

![Coreander home](assets/home.png)
*Coreander home*

## Features
* Single binary with all dependencies included. Just download and run, no installation required.
* Search by author, title and even document series ([Calibre's](https://calibre-ebook.com/) `series` meta supported)
* Improved search for documents with metadata in English, Spanish, French, Italian, German and Portuguese, including genre and singular/plural forms of words in the results among others.
* Estimated reading time calculation.
* Responsive web interface available in English, Spanish, German, Russian and French, more languages can be easily added.
* New documents added or removed to/from the library folder are automatically indexed (Linux only).
* [Send to email supported](#send-to-email).
* Read indexed epubs and PDFs from Coreander's interface thanks to [foliate-js](https://github.com/johnfactotum/foliate-js).
* Select text while logged in to save an annotation with an optional comment. Saved annotations are highlighted when you reopen the book; click one to view its comment or remove it. Annotations are not yet supported in PDFs or books with fixed page layouts.
* Reading progress sync between multiple devices, E.G.: start reading in your cellphone and resume reading from your tablet where you left off.
* Restrictable access only to registered users.
* Upload documents through the web interface.
* Download as kepub (epub for Kobo devices) converted on the fly thanks to [Kepubify](https://github.com/pgaskin/kepubify).
* Gather information about authors from [Wikidata](https://wikidata.org).
* Show Goodreads ratings, author biographies and book and author links through [BiblioReads](#biblioreads-integration).

## Installation

Binaries for Windows 64 bit, Linux 32 and 64 bits for both X86 and ARM (Raspberry Pi and other SBCs) and Macs with Intel and Apple processors are available at [releases](https://github.com/svera/coreander/releases/latest). Just download and unzip the one appropriate for your system.

### Building from source
Coreander's only requirement is the Go compiler. The minimum required Go version is stated in the [`go.mod`](go.mod) file.

When cloning Coreander's repository, use Git's `--recurse-submodules` flag to also retrieve `foliate-js` contents as well, which is required for the reader component:

```
git clone git@github.com:svera/coreander.git --recurse-submodules
```

There are two possibilities for building Coreander from source:
* If you have [Mage](https://magefile.org) installed in your system, just type `mage install` from the source code folder.
* Otherwise, a simple `go build` or `go install` will do, although no version information will be added to the executable.

Release builds (`mage build <platform>` or `mage release`) disable cgo and explicitly target the baseline `GOAMD64=v1` on x86-64, so they do not depend on the build machine's native C compiler CPU settings. For an equivalent portable Linux x86-64 build from source, use `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 GOAMD64=v1 go build`.

Reader interaction regression tests can be run with Node.js using its built-in test runner: `node --test internal/webserver/js-tests/*.test.mjs`.

## How to use
Although it can be executed as any desktop app, Coreander is designed to be run as a service managed by [systemd](https://systemd.io) or any other service manager. For example, in Raspberry Pi OS, just create a file called `/etc/systemd/system/coreander.service` with the following contents:

```
[Unit]
Description=coreander

[Service]
Restart=always
RestartSec=5s
WorkingDirectory=<absolute path to directory which contains coreander binary>
ExecStart=<absolute path to coreander binary>
PermissionsStartOnly=true
SyslogIdentifier=coreander
User=<user which will execute this service>
Environment="LIB_PATH=<absolute path to the library>"

```

then, start the service with `service coreander start`. You can manage it with the usual commands `start`, `stop` and `status`. Refer to your service manager documentation for more information.

Coreander requires the absolute path where your documents are located as an argument. You can also pass it through the `LIB_PATH` environment variable.

On first run, Coreander will index the documents in your library, creating a database with those entries located at `$home/coreander/index`. Depending on your system's performance and the size of your library this may take a while. Also, the database can grow fairly big, so make sure you have enough free space on disk.

Every time it is run, the application scans the library folder only for documents not yet indexed and adds them to the index. You can force to index all documents whether they were previously indexed or not by passing the `--force-indexing` flag or setting the environment variable `FORCE_INDEXING` to `true`.

Even if the application is still indexing entries, you can access its web interface right away. Just open a web browser and go to `localhost:3000` (replace `localhost` with the hostname / IP address of the machine where the server is running if you want to access it from another system). It is possible to change the listening port just executing the application with the `-p` or `--port` flags, or the `PORT` environment variable (e. g. `coreander -p 4000` or `PORT=4000 coreander`)

For access over your local network, set `FQDN` to the server's hostname or IP address. When `FQDN` has no explicit port, Coreander appends the listening port: `FQDN=192.168.1.139` with `PORT=4000` generates links to `192.168.1.139:4000`. An explicit port in `FQDN` overrides this default. `FQDN` does not change the listening address or port. The document reader loads documents from the same address and port as the page you opened, independently of `FQDN`.

### Setting up an Internet-facing server

If you plan to set up Coreander in a public Internet server such as a VPS, using [Caddy](https://caddyserver.com/) as a reverse proxy is strongly recommended, as it is dead simple to set up and comes with several niceties such as HTTPS out of the box through [Let's Encrypt](https://letsencrypt.org/).

For example, if you have Coreander listening to port 3000 in your server and a domain called `coreander.example.com` that points to the IP address of your server, you can just tell Caddy to route requests to `coreander.example.com` to Coreander by putting this in Caddy's `Caddyfile`:

```
coreander.example.com {
    reverse_proxy :3000
}
```

Refer to [Caddy documentation](https://caddyserver.com/docs) for more information.

When using a reverse proxy, include its client-facing port in `FQDN`, for example `FQDN=coreander.example.com:443` for the HTTPS setup above (or `:80` for HTTP), so generated links do not use Coreander's internal listening port.

### BiblioReads integration

Coreander can use [BiblioReads](https://github.com/nesaku/biblioreads), an alternative Goodreads front-end, to find Goodreads book and author links and display book ratings on document detail pages. Lookups are disabled by default and require explicitly configured endpoints. BiblioReads asks API and automation users to host their own instance; configure an instance you host, or one whose operator explicitly permits automated library-wide requests. No API key or Goodreads account is required. **You can find a list of public endpoints at https://github.com/nesaku/BiblioReads#instances**.

To enable lookups, pass your permitted endpoints as a comma-separated list. Requests are spread across only these endpoints, with automatic failover when one is unavailable. Configuring multiple permitted instances can improve lookup throughput by spreading requests across them; actual performance depends on each instance's availability and capacity. There are no built-in public endpoints or public-instance fallback:

```sh
coreander --review-source-instances=https://br.example.org,https://br2.example.org /absolute/path/to/library
```

Alternatively, set `REVIEW_SOURCE_INSTANCES` to the same comma-separated list. The flag may also be repeated and overrides the environment variable. Instance URLs must use HTTP or HTTPS and serve the BiblioReads API.

To refresh ratings for matched books automatically, set both `--review-source-refresh-start` and `--review-source-refresh-end`, or `REVIEW_SOURCE_REFRESH_START` and `REVIEW_SOURCE_REFRESH_END`, to different whole hours from 0 to 23 in the server's local timezone. The start is inclusive and the end exclusive; for example, `--review-source-refresh-start=22 --review-source-refresh-end=6` runs from 10 p.m. until 6 a.m. the next day. Refresh is disabled when neither setting is provided and requires configured endpoints when enabled. `--review-source-refresh-frequency` or `REVIEW_SOURCE_REFRESH_FREQUENCY` sets the number of days between completed passes, defaulting to 7. The interval is measured from the start date of the window in which the previous pass completed. After initial library indexing, the worker resumes unfinished work in subsequent windows; if Coreander is stopped for an entire window, it waits until the next one. This adds library-wide requests, so use only endpoints whose operators permit this traffic. Existing ratings are retained when a refresh fails. When a daylight-saving transition repeats an hour, the first occurrence is used for the boundary; a skipped boundary moves to the first valid time after it.

When lookups are enabled, author pages also show available Goodreads biographies. Biography retrieval requires a BiblioReads instance running version 4.5.1 or newer. Biographies in another language are automatically translated using Google Translate and marked as translations. When gendered alternatives are available, the author's Wikidata gender is used if known. Click the translation notice to read the original, or "Show more" to expand a long biography.

Admins can open "Is not the right author or data is outdated?" in the author card to correct the Goodreads profile or refresh its biography and cached translations. Leave the Goodreads field blank to remove the Goodreads link and biography.

### Email

Some features rely on having an SMTP email service set up, and won't be available otherwise:

* Send document to email.
* Recover user password.
* Invite new users.

You can use any email service that allows sending emails using the SMTP protocol, like [GMX](https://gmx.com/mail). The following flags or environment variables need to be defined:

|Flag|Environment variable|Description|
|----|--------------------|-----------|
|`--smtp-server`  | `SMTP_SERVER`  | The URL of the SMTP server to be used, for example `mail.gmx.com`.|
|`--smtp-port`    | `SMTP_PORT`    | The port number used by the email service, defaults to `587`. |
|`--smtp-user`    | `SMTP_USER`    | The user name. |
|`--smtp-password`| `SMTP_PASSWORD`| User's password. |

#### Send to email

Coreander can send documents through email. This way, you can take advantage of services such as [Amazon's send to email](https://www.amazon.com/gp/help/customer/display.html?nodeId=G7NECT4B4ZWHQ8WV), which also automatically converts EPUB and other formats to the target device.

### User management and access restriction

Coreander distinguishes between two kinds of users: regular users and administrator users, with the latter being the only ones with the ability to create new users and upload and delete documents.

By default, Coreander allows unrestricted access to its contents, except management areas which require an administrator user. To allow access only to registered users in the whole application, pass the `-a` or `--require-auth` flags, or the `REQUIRE_AUTH=true` environment variable.

On first run, Coreander creates an admin user with the following credentials:

* Email: `admin@example.com`
* Password: `admin`

> [!CAUTION]
> For security reasons, it is strongly encouraged to add a new admin and remove the default one as soon as possible.

### TextRank keyword extraction

Coreander uses [TextRank](https://github.com/DavidBelicza/TextRank) to automatically extract keywords (single words and two-word phrases) from the text of EPUB documents during indexing. TextRank builds a graph where words are nodes and an edge connects two words whenever they appear near each other in the text; words that co-occur with many other important words end up with a higher rank, similarly to how Google's PageRank ranks web pages by how many other important pages link to them. The highest-ranked words and phrases become a document's keywords.

> [!NOTE]
> This analysis process may take up to several hours depending on the host system and the size of the library.

These extracted keywords power two features:

* **Search**: keywords are indexed alongside title, author and other metadata, so a document can be found by searching for a term that appears frequently in its text even if it's not part of its declared metadata.
* **Similar documents**: when viewing a document, Coreander suggests others that share a meaningful number of its top keywords.

Before ranking, Coreander detects the document's language(s) (falling back to full text detection if the EPUB doesn't declare one) and filters out stop words (common words like "the" or "and" that carry no distinctive meaning) for each detected language, plus English stop words always, since documents often mix in English terms regardless of their main language.

Not every word or phrase TextRank finds is kept: only those whose occurrence count is close enough to the most frequent one survive, controlled by `--min-occurrence-ratio` (see table below). This avoids keeping words that only appear once or twice in an otherwise repetitive document, which would otherwise look important simply because they're compared against a low baseline.

Separately, once keywords exist across the whole library, any phrase or word that turns out to be too common there (a genre-wide word, or a series' recurring character name) is stripped from every document that has it. A phrase is also stripped if either of its words is too common, since a pair built around a common word may not be distinctive enough to relate documents. This whole-library pruning pass runs after every full (re)indexing, and again in the background whenever enough documents are added or removed since the last pass, controlled by `--common-textrank-entry-ratio`, `--min-common-textrank-absolute-count` and `--prune-change-trigger-ratio` (see table below).

To avoid suggesting unrelated books, recommendations normally require at least two different shared keyword phrases. Phrases found throughout the library are ignored for recommendations, but remain available for ordinary searches. If no books are a close enough match, no recommendations are shown.

Subjects help narrow the results too: when both books have subjects that are uncommon in your library, they must share at least one. Broad labels are ignored if too many books use them. Books without subjects can still be recommended based on their shared phrases. Subject names are not translated or matched by meaning, so related books with different labels may be missed.

Recommendations update in the background as your library changes, so new books or edited subjects may not affect them immediately. After an upgrade or a change to `--max-similarity-phrase-frequency`, recommendations may be temporarily unavailable while Coreander updates them. You do not need to force a reindex when changing the three recommendation settings below.

Library-wide keyword clean-up uses temporary disk space to keep memory usage down on large libraries. Ensure the system's temporary directory has free space. If it is RAM-backed or too small, set `TMPDIR` to a directory on a disk with enough space. Temporary counting files are removed when the pass finishes, including when it reports an error; if the process is forcibly killed, its `coreander-textrank-*` temporary directory may remain.

You can fine-tune this behavior with the following flags:

|Flag|Environment variable|Description|
|----|--------------------|-----------|
|`--min-occurrence-ratio`             |`MIN_OCCURRENCE_RATIO`               |Raise it to keep only the most frequent, most representative keywords per document (fewer, more precise search/similarity matches); lower it (down to 0, which disables text ranking altogether) to keep more of the long tail of less frequent keywords (broader matches, more noise).|
|`--max-similarity-phrases`           |`MAX_SIMILARITY_PHRASES`             |Raise it so documents with many phrases are matched more accurately when looking for similar documents, at the cost of slower queries; lower it for faster queries that only rely on each document's most important phrases.|
|`--max-similarity-phrase-frequency`  |`MAX_SIMILARITY_PHRASE_FREQUENCY`    |Controls which phrases are too common to use for recommendations. Defaults to `0.01` (1% of books). Raise it to allow more common phrases; lower it for stricter matching. Phrases shared by up to 20 books are allowed regardless of this percentage, to accommodate small libraries. Accepts values greater than 0 and up to 1.|
|`--min-similarity-shared-phrases`    |`MIN_SIMILARITY_SHARED_PHRASES`      |How many different uncommon keyword phrases two books must share. Raise it for fewer, stronger matches; lower it for more suggestions that may be less relevant. Defaults to `2`; must be at least `1`.|
|`--max-similarity-subject-frequency`|`MAX_SIMILARITY_SUBJECT_FREQUENCY`   |Controls which subjects are too broad to help narrow recommendations. Defaults to `0.20` (20% of books). Raise it to use broader subjects; lower it to ignore more common labels. Subjects used by up to 20 books are allowed regardless of this percentage, to accommodate small libraries. Accepts values greater than 0 and up to 1.|
|`--max-similarity-candidates`        |`MAX_SIMILARITY_CANDIDATES`          |Doesn't affect TextRank extraction itself, but controls how strict the "similar documents" feature is once keywords exist. Maximum number of top-scoring matches a "similar document" query considers before pruning by `min-similarity-score-ratio` and paginating. Higher values lower the chance of a genuinely similar document being cut off before scoring, at the cost of slower queries; lower values speed queries up but risk missing weaker true matches. Defaults to 200.|
|`--min-similarity-score-ratio`       |`MIN_SIMILARITY_SCORE_RATIO`         |Doesn't affect TextRank extraction itself, but controls how strict the "similar documents" feature is once keywords exist. Minimum fraction of the best match's score a document must reach to be considered similar enough to show in a "similar document" query. Higher values give fewer but more relevant results (a "similar documents" list can end up empty); lower values show more results but risk weak, coincidental matches. Defaults to 0.3.|
|`--max-textrank-words`               |`MAX_TEXTRANK_WORDS`                 |Caps how many words of a document's text TextRank analysis considers. If a document's text is longer, only its first `max-textrank-words` words are analyzed, and its keywords end up based on that opening portion rather than the whole text (its word count still reflects the whole document). TextRank builds an in-memory graph that grows with every word occurrence, not just distinct words, so a very long or repetitive document can use a large amount of RAM for a single document, even without concurrent indexing. Defaults to `-1`, which computes a safe value automatically from the host's total RAM and the number of indexing workers (see `--index-workers`); set it to a positive number to override that with an explicit cap, or to `0` to disable the cap entirely.|
|`--common-textrank-entry-ratio`      |`COMMON_TEXTRANK_ENTRY_RATIO`        |Raise it so only phrases/words shared by a larger fraction of the library get pruned as "too common" (less aggressive pruning, more keywords kept); lower it to prune more aggressively. A phrase is pruned if the exact phrase is common or if either constituent word is common.|
|`--min-common-textrank-absolute-count`|`MIN_COMMON_TEXTRANK_ABSOLUTE_COUNT`|Raise it so small libraries need more documents sharing a phrase/word before it's considered common enough to prune; mainly relevant for small libraries, where a low document count could otherwise make a ratio-based threshold trigger on just a couple of shared documents.|
|`--prune-change-trigger-ratio`       |`PRUNE_CHANGE_TRIGGER_RATIO`         |Raise it so the whole-library pruning pass only re-runs in the background after a bigger fraction of the library has changed since the last pass; lower it to keep common-entry statistics fresher at the cost of more frequent background scans.|

Changing `--min-occurrence-ratio` or the effective `--max-textrank-words` limit triggers a full reindex so stored keywords match the settings.

### Other settings

Run `coreander -h` or `coreander --help` to see help.

In case both a flag and its equivalent environment variable are passed, flag takes precedence.

|Flag|Environment variable|Description|
|----|--------------------|-----------|
|                                     |`LIB_PATH`                | Absolute path to the folder containing the documents.
|`-p` or `--port`                     |`PORT`                    | Port number in which the webserver listens for requests. Defaults to 3000.
|`-b` or `--batch-size`               |`BATCH_SIZE`              | Number of documents persisted by the indexer in one write operation. Defaults to 100.
|`--index-workers`                    |`INDEX_WORKERS`           | Parallel workers for metadata extraction during indexing. `0` (default) uses an automatic count based on CPUs (capped at 64); `1` is sequential; `2` or higher sets an explicit pool size (also capped at 64).
|`--cover-max-width`                  |`COVER_MAX_WIDTH`         | Maximum horizontal size for documents cover thumbnails in pixels. Defaults to 600.
|`--author-image-max-width`           |`AUTHOR_IMAGE_MAX_WIDTH`  | Maximum horizontal size for author images in pixels. Set to 0 to keep original image size. Defaults to 600.
|`--illustrated-min-amount`           |`ILLUSTRATED_MIN_AMOUNT`  | Minimum number of illustrations (excluding cover) for a document to be considered illustrated. Only raster images in PNG, GIF and JPEG formats are taken into account. Defaults to 2.
|`--illustrated-min-size`             |`ILLUSTRATED_MIN_SIZE`    | Minimum size in megapixels for an image to count as an illustration. Defaults to 0.25.
|`-c` or `--cache-dir`                |`CACHE_DIR`                       | Directory where to store cache files. Defaults to `~/.coreander/cache`.
|`--cache-max-size`                   |`CACHE_MAX_SIZE`                  | Maximum total size of the cache directory in megabytes. Oldest files are evicted first when the limit is reached. Set to 0 for unlimited. Defaults to 500.
|`--client-static-cache-ttl`          |`CLIENT_STATIC_CACHE_TTL`         | Client-side cache duration for static assets (CSS, JS, images) in seconds. Defaults to 31536000 (1 year).
|`--client-dynamic-image-cache-ttl`   |`CLIENT_DYNAMIC_IMAGE_CACHE_TTL`  | Client-side cache duration for dynamically generated images (covers, author images) in seconds. Defaults to 86400 (24 hours).
|`--server-static-cache-ttl`          |`SERVER_STATIC_CACHE_TTL`         | Server-side cache duration for static assets (CSS, JS, images) in seconds. Defaults to 31536000 (1 year).
|`--server-dynamic-image-cache-ttl`   |`SERVER_DYNAMIC_IMAGE_CACHE_TTL`  | Server-side cache duration for dynamically generated images (covers, author images) in seconds. Defaults to 86400 (24 hours).
|`--review-source-instances`         |`REVIEW_SOURCE_INSTANCES`        | Comma-separated HTTP or HTTPS BiblioReads endpoints you host or whose operators permit automation. Multiple instances can improve lookup throughput. Required to enable lookups; defaults to none. Omit and unset the environment variable to disable lookups. The flag may be repeated. For example: `--review-source-instances=http://localhost:8080`.
|`--review-source-cache-ttl`         |`REVIEW_SOURCE_CACHE_TTL`        | Duration in seconds for which review-source responses are cached in memory. Set to 0 to disable caching. Defaults to 86400 (24 hours).
|`--review-source-refresh-start`      |`REVIEW_SOURCE_REFRESH_START`     | Inclusive local start hour (0–23) for scheduled ratings refresh. Requires the end hour and configured review-source instances.
|`--review-source-refresh-end`        |`REVIEW_SOURCE_REFRESH_END`       | Exclusive local end hour (0–23) for scheduled ratings refresh. An end earlier than the start runs into the next day.
|`--review-source-refresh-frequency`  |`REVIEW_SOURCE_REFRESH_FREQUENCY` | Positive number of days between completed refresh passes. Defaults to `7`.
|`-f` or `--force-indexing`           |`FORCE_INDEXING`          | Whether to force indexing already indexed documents or not. Defaults to false.
|`-s` or `--jwt-secret`               |`JWT_SECRET`              | String to use to sign JWTs.
|`-a` or `--require-auth`             |`REQUIRE_AUTH`            | Require authentication to access the application if true. Defaults to false.
|`--min-password-length`              |`MIN_PASSWORD_LENGTH`     | Minimum length acceptable for passwords. Defaults to 5.
|`--words-per-minute`                 |`WORDS_PER_MINUTE`        | Defines a default words per minute reading speed that will be used for not logged-in users. Defaults to 250.
|`--session-timeout`                  |`SESSION_TIMEOUT`         | Specifies the maximum time a user session may last, in hours. Floating-point values are allowed. Defaults to 24 hours.
|`--recovery-timeout`                 |`RECOVERY_TIMEOUT`        | Specifies the maximum time a user recovery link may last, in hours. Floating-point values are allowed. Defaults to 2 hours.
|`--invitation-timeout`               |`INVITATION_TIMEOUT`      | Specifies the maximum time a user invitation link may last, in hours. Floating-point values are allowed. Defaults to 72 hours.
|`--invite-email-list-max-length`     |`INVITE_EMAIL_LIST_MAX_LENGTH` | Maximum length in bytes of the comma-separated invitation email list field (admin invite form). Defaults to 2000.
|`--invite-max-recipients`           |`INVITE_MAX_RECIPIENTS`   | Maximum number of distinct email addresses allowed in one invitation submit. Defaults to 50.
|`-u` or `--upload-document-max-size` |`UPLOAD_DOCUMENT_MAX_SIZE`| Maximum document size allowed to be uploaded to the library, in megabytes. Set this to 0 to unlimit upload size. Defaults to 20 megabytes.
|`-m` or `--share-comment-max-size`   |`SHARE_COMMENT_MAX_SIZE`  | Maximum length for share comments in characters. Defaults to 280.
|`--share-max-recipients`             |`SHARE_MAX_RECIPIENTS`    | Maximum number of recipients allowed when sharing a document. Defaults to 10.
|`-d` or `--fqdn`                     |`FQDN`                    | Hostname or IP address of the server. Defaults to `localhost` and uses `PORT` unless an explicit port is included (e. g. example.com:443 for an HTTPS reverse proxy).
|`-v` or `--version`                  |                          | Show version number.


## Screenshots

![Search results in dark mode](assets/search-results.png)
*Search results in dark mode*

![Document detail](assets/doc-detail.png)
*Document detail*

![Reading interface](assets/reading.png)
*Reading interface*

![Reading interface](assets/reading-mobile.png)
*Reading interface in mobile device*
