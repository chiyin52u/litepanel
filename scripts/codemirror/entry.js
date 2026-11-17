import { basicSetup } from "codemirror";
import { EditorView, keymap } from "@codemirror/view";
import { EditorState } from "@codemirror/state";
import { StreamLanguage } from "@codemirror/language";
import { SearchQuery, setSearchQuery, findNext, findPrevious, search, openSearchPanel } from "@codemirror/search";
import { javascript } from "@codemirror/lang-javascript";
import { json } from "@codemirror/lang-json";
import { html } from "@codemirror/lang-html";
import { css } from "@codemirror/lang-css";
import { markdown } from "@codemirror/lang-markdown";
import { xml } from "@codemirror/lang-xml";
import { yaml } from "@codemirror/lang-yaml";
import { php } from "@codemirror/lang-php";
import { shell } from "@codemirror/legacy-modes/mode/shell";
import { nginx } from "@codemirror/legacy-modes/mode/nginx";
import { dockerFile } from "@codemirror/legacy-modes/mode/dockerfile";
import { go as goMode } from "@codemirror/legacy-modes/mode/go";
import { python } from "@codemirror/legacy-modes/mode/python";
import { sql } from "@codemirror/legacy-modes/mode/sql";
import { toml } from "@codemirror/legacy-modes/mode/toml";
import { properties } from "@codemirror/legacy-modes/mode/properties";

const panelTheme = EditorView.theme({
  "&": {
    height: "100%",
    fontSize: "13px",
    border: "1px solid #d7e3dc",
    borderRadius: "10px",
    backgroundColor: "#ffffff",
  },
  ".cm-scroller": {
    fontFamily: 'Cascadia Mono, Consolas, "Sarasa Mono SC", monospace',
    lineHeight: "1.45",
  },
  ".cm-content": { caretColor: "#2f9e6b", padding: "8px 0" },
  ".cm-line": { padding: "0 12px" },
  "&.cm-focused": { outline: "none" },
  "&.cm-focused .cm-cursor": { borderLeftColor: "#2f9e6b" },
  "&.cm-focused .cm-selectionBackground, .cm-selectionBackground, ::selection": {
    backgroundColor: "rgba(47, 158, 107, 0.22)",
  },
  ".cm-activeLine": { backgroundColor: "rgba(47, 158, 107, 0.06)" },
  ".cm-activeLineGutter": { backgroundColor: "rgba(47, 158, 107, 0.08)" },
  ".cm-gutters": {
    backgroundColor: "#f4f8f5",
    color: "#7a8f84",
    borderRight: "1px solid #d7e3dc",
  },
  ".cm-lineNumbers .cm-gutterElement": { padding: "0 10px 0 8px", minWidth: "36px" },
  ".cm-matchingBracket": {
    backgroundColor: "rgba(47, 158, 107, 0.18)",
    outline: "1px solid rgba(47, 158, 107, 0.45)",
  },
  ".cm-searchMatch": { backgroundColor: "rgba(197, 146, 20, 0.28)" },
  ".cm-searchMatch.cm-searchMatch-selected": {
    backgroundColor: "rgba(197, 146, 20, 0.5)",
  },
});

function languageFor(filename = "") {
  const name = String(filename).toLowerCase();
  const base = name.split(/[\\/]/).pop() || "";
  if (base === "dockerfile" || base.endsWith(".dockerfile")) return StreamLanguage.define(dockerFile);
  if (base === "nginx.conf" || base.endsWith(".nginx") || name.includes("nginx") && base.endsWith(".conf")) {
    return StreamLanguage.define(nginx);
  }
  if (base.endsWith(".json") || base.endsWith(".jsonc")) return json();
  if (base.endsWith(".yml") || base.endsWith(".yaml")) return yaml();
  if (base.endsWith(".xml") || base.endsWith(".xsl") || base.endsWith(".svg")) return xml();
  if (base.endsWith(".html") || base.endsWith(".htm") || base.endsWith(".shtml")) return html();
  if (base.endsWith(".css") || base.endsWith(".scss") || base.endsWith(".less")) return css();
  if (base.endsWith(".md") || base.endsWith(".markdown")) return markdown();
  if (base.endsWith(".php")) return php();
  if (base.endsWith(".js") || base.endsWith(".mjs") || base.endsWith(".cjs") || base.endsWith(".ts") || base.endsWith(".tsx") || base.endsWith(".jsx")) {
    return javascript({ typescript: base.endsWith(".ts") || base.endsWith(".tsx") });
  }
  if (base.endsWith(".sh") || base.endsWith(".bash") || base.endsWith(".zsh") || base.endsWith(".service") || base.endsWith(".env") || base === "makefile") {
    return StreamLanguage.define(shell);
  }
  if (base.endsWith(".go")) return StreamLanguage.define(goMode);
  if (base.endsWith(".py")) return StreamLanguage.define(python);
  if (base.endsWith(".sql")) return StreamLanguage.define(sql);
  if (base.endsWith(".toml")) return StreamLanguage.define(toml);
  if (base.endsWith(".ini") || base.endsWith(".conf") || base.endsWith(".cfg") || base.endsWith(".properties")) {
    return StreamLanguage.define(properties);
  }
  return null;
}

function create(parent, opts = {}) {
  const lang = languageFor(opts.filename || opts.path || "");
  const extensions = [
    basicSetup,
    search({ top: true }),
    panelTheme,
    EditorView.lineWrapping,
    EditorView.updateListener.of((update) => {
      if (update.docChanged && typeof opts.onChange === "function") {
        opts.onChange(update.state.doc.toString());
      }
    }),
    keymap.of([
      {
        key: "Mod-f",
        run: (view) => {
          if (typeof opts.onFind === "function") {
            opts.onFind();
            return true;
          }
          return openSearchPanel(view);
        },
      },
      {
        key: "F3",
        run: (view) => findNext(view),
      },
      {
        key: "Shift-F3",
        run: (view) => findPrevious(view),
      },
      {
        key: "Mod-g",
        run: (view) => findNext(view),
      },
      {
        key: "Shift-Mod-g",
        run: (view) => findPrevious(view),
      },
      {
        key: "Mod-s",
        run: () => {
          if (typeof opts.onSave === "function") opts.onSave();
          return true;
        },
      },
    ]),
  ];
  if (lang) extensions.push(lang);

  const view = new EditorView({
    state: EditorState.create({
      doc: opts.doc ?? "",
      extensions,
    }),
    parent,
  });

  return {
    getValue() {
      return view.state.doc.toString();
    },
    setValue(text) {
      view.dispatch({
        changes: { from: 0, to: view.state.doc.length, insert: String(text ?? "") },
      });
    },
    setSearch(query) {
      const q = String(query ?? "");
      view.dispatch({
        effects: setSearchQuery.of(new SearchQuery({
          search: q,
          caseSensitive: false,
          literal: true,
        })),
      });
    },
    findNext() {
      return findNext(view);
    },
    findPrevious() {
      return findPrevious(view);
    },
    focus() {
      view.focus();
    },
    destroy() {
      view.destroy();
    },
  };
}

window.LitePanelCM = { create, languageFor };
