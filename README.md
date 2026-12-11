# md2html

Turn a UTF-8 Markdown file into an HTML page you can open directly in a browser. The page includes an outline for longer documents, syntax highlighting, and Mermaid diagrams. Use the local editing mode to check off tasks and save the changes back to Markdown.

## Install and convert

Install with Go 1.25 or newer.

```sh
go install github.com/rontrandev/md2html@latest
md2html notes.md
```

Make sure your Go binary directory is on your `PATH`. Go installs to `GOBIN` when set and otherwise uses the `bin` directory under `GOPATH`. Replace `notes.md` with the path to your Markdown file. By default, `notes.md` becomes `notes.html` in the same directory, and the CLI opens it in your default browser.

```sh
md2html -o output.html --title "Project notes" notes.md
md2html -o ~/Downloads Archive/final-report.md
md2html --force --no-open notes.md
md2html --version
md2html version
md2html --help
```

Use `-o`/`--output` to choose an output file or an existing output directory, `-f`/`--force` to replace an existing output, and `--no-open` to skip opening the browser. The browser tab uses the front matter `title`, the first level-one heading, or the input filename without its extension. Use `--title` to override it.

Local links to existing Markdown files are exported recursively, and their links are updated to point to the corresponding HTML files. Cycles are handled automatically; missing Markdown files and external links are left unchanged. With `-o`, linked pages use the same relative paths under the output directory. Linked files outside the input directory are placed under `_external` within the output directory. Existing generated pages require `--force` to replace. The `--title` override applies to the main page.

The HTML includes its own styles and scripts, including Mermaid when the document contains diagrams. Relative links and images resolve from the exported file's location. Remote images still load from their original URLs.

## Edit tasks in the browser

```sh
md2html serve notes.md
```

The command starts a local server for one file and prints its URL. Clicking a task checkbox updates the original Markdown file. Wait for the **Saved to Markdown** message before closing the page. If the file changes in another editor or tab, reload the page before continuing. Press Ctrl+C in the terminal to stop the server.

Use the HTML export to share a read-only copy or to browse relative files and images. The editing server only serves the document.

## Shell completion

Generate shell completions for `bash`, `zsh`, `fish`, or `powershell`:

```sh
source <(md2html completion zsh)
md2html completion --help
```

## Markdown features

- Tables, strikethrough, autolinks, and task lists follow GitHub Flavored Markdown.
- YAML front matter (`---` ... `---`) at the start of a file is rendered as an HTML table above the document, and a `title` field sets the browser title unless `--title` is passed.
- Label fenced code with a language such as `go`, `sql`, or `bash` for syntax highlighting. Use single backticks for inline code and ` ``double backticks`` ` for an inline highlight.
- An outline links to headings when the document has at least two. Use the theme buttons to pick light, dark, or your system setting.
- Fenced `mermaid` blocks render in a viewer with zoom, pan, and fit controls. The source stays available if rendering fails or JavaScript is off. Diagram size and edge limits apply. Mermaid configuration directives and YAML configuration are disabled. [Mermaid syntax guide](https://mermaid.js.org/intro/)

### XML callouts

Put matching XML tags on their own lines to turn the Markdown between them into a callout.

```markdown
<constraints>
- Review the API contract.
- Keep the existing endpoints working.
</constraints>
```

Open **XML source** to see the original fragment. To extract the fragments programmatically, parse the HTML and read `textContent` from elements matching `[data-agent-xml]` in document order.

## Development

From a local checkout, use `go install .` to install your working copy.

```sh
go build .
go test ./...
go vet ./...
```

The browser bundle is checked in. You only need Node.js 22.12 or newer to rebuild it.

```sh
npm --prefix tools/mermaid ci --ignore-scripts
npm --prefix tools/mermaid run build
```

## License

Project code is available under the [MIT License](LICENSE). The bundled Mermaid code and its dependencies carry their own [redistribution notices](internal/convert/assets/mermaid-notices.txt).
