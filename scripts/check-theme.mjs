import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";

const palette = readFileSync("internal/theme/tokens.css", "utf8");
const tokens = new Map(
  [...palette.matchAll(/(--[\w-]+):\s*([^;]+);/g)].map(([, name, value]) => [name, value]),
);

const files = [
  "index.html",
  "desktop/host.go",
  "internal/api/practice_lab.go",
  "internal/api/practice_tasks.go",
  "internal/workspace/groups.go",
  "internal/workspace/profiles.go",
  "internal/workspace/templates.go",
  "internal/workspace/csv_import.go",
  ...readdirSync("src", { recursive: true })
    .filter((name) => /\.(?:css|tsx?|svg)$/.test(name) && !name.includes(".test."))
    .map((name) => join("src", name)),
];
const errors = [];
const definitions = new Set(tokens.keys());
const references = new Map();
for (const file of files) {
  const source = readFileSync(file, "utf8");
  for (const [, name] of source.matchAll(/(--[\w-]+)\s*:/g)) definitions.add(name);
  for (const [, name] of source.matchAll(/(?:var\(\s*|getPropertyValue\(["'])(--[\w-]+)/g))
    references.set(name, file);
  const lines = source.split("\n");
  for (const [index, line] of lines.entries()) {
    // Limit word matching to paint declarations. Labels and placeholder examples are content.
    const literal =
      /#[\da-f]{3,4}\b|#[\da-f]{6}(?:[\da-f]{2})?\b|\b(?:rgba?|hsla?|hwb|(?:ok)?l(?:ab|ch)|color(?=\(\s*(?:from|srgb|display-p3)))\(|\bNewRGBA?\(\s*\d/i;
    const named =
      /(?:^|[;{\s])(?:[\w-]*color|background|fill|stroke)\s*[:=]\s*["']?(?!var\b|inherit\b|currentcolor\b|none\b|unset\b|initial\b|revert\b)[a-z]+(?=\s*[;"'}])/i;
    const styles =
      /\.(?:tsx?|go)$/.test(file) && !source.includes("<style>")
        ? line.replace(/([:=])\s*([a-zA-Z]\w*)\b/g, "$1")
        : line;
    if (literal.test(line) || named.test(styles))
      errors.push(file + ":" + (index + 1) + " uses a literal color. Use a theme token.");
  }
}
for (const [token, file] of references)
  if (!definitions.has(token)) errors.push(file + " refers to undefined " + token);
for (const token of ["--profile-default", "--canvas"]) {
  if (!/^#[\da-f]{6}$/i.test(tokens.get(token) ?? ""))
    errors.push(token + " requires a six-digit hex value for native controls.");
}
if (errors.length) {
  console.error(errors.join("\n"));
  process.exitCode = 1;
} else {
  console.log(
    "Theme check passed for " +
      tokens.size +
      " shared tokens and " +
      files.length +
      " source files.",
  );
}
