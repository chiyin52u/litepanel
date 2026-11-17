const fs = require("fs");
const path = "internal/web/static/app.js";
let s = fs.readFileSync(path, "utf8");
let n = 0;

// Convert remaining `$("#m-ok").onclick = async () => {` (and similar action ids) to bindBusy,
// but only when not already bindBusy.
const re = /\$\("#(m-ok|m-use|m-reissue|m-renew|log-clear|log-refresh)"\)\.onclick\s*=\s*(?!bindBusy)(async\s*)?\(\)\s*=>\s*\{/g;
s = s.replace(re, (m, id, asyncKw) => {
  n += 1;
  return `bindBusy($("#${id}"), ${asyncKw || ""}() => {`;
});

// Fix closing: bindBusy needs `});` instead of `};` for these blocks is hard.
// The pattern bindBusy($("#x"), async () => { ... });  -- original was .onclick = async () => { ... };
// So the closing `};` after the function still works if it's `});` - wait:
// Original: $("#m-ok").onclick = async () => { ... };
// New:     bindBusy($("#m-ok"), async () => { ... });
// The closing was `};` which closes arrow and statement. For bindBusy we need `});`
// i.e. close arrow AND close bindBusy call.
// So every converted block's final `};` that matched the onclick assignment needs to become `});`

// Safer approach: only convert simple single-line or manually fix closings by pairing braces.
// Revert this approach and do line-by-line for remaining known spots.

fs.writeFileSync(path, s);
console.log("opened", n, "- file may need closing paren fixes");
