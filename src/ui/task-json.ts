export function parseTaskJSON(source: string): unknown {
  let duplicate: boolean;
  let value: unknown;
  try {
    duplicate = hasDuplicateKeys(source);
    // Let the native parser report malformed JSON even if the scan found a duplicate.
    value = JSON.parse(source);
  } catch {
    throw new SyntaxError("Invalid configuration JSON.");
  }
  if (duplicate) {
    throw new SyntaxError(
      "Configuration JSON contains a duplicate object key. Remove the repeated key.",
    );
  }
  return value;
}

function hasDuplicateKeys(source: string): boolean {
  const objects: Set<string>[] = [];
  const colon = /[ \t\n\r]*:/y;

  for (let index = 0; index < source.length; index++) {
    switch (source[index]) {
      case "{":
        objects.push(new Set());
        break;
      case "}":
        objects.pop();
        break;
      case '"': {
        const start = index++;
        while (index < source.length && source[index] !== '"') {
          index += source[index] === "\\" ? 2 : 1;
        }

        // In valid JSON, only object keys have a colon after their closing quote.
        const keys = objects.at(-1);
        colon.lastIndex = index + 1;
        if (keys && colon.test(source)) {
          const key: string = JSON.parse(source.slice(start, index + 1));
          if (keys.has(key)) return true;
          keys.add(key);
        }
        break;
      }
    }
  }
  return false;
}
