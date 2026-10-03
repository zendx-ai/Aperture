/** Public addresses retain provenance while omitting authority credentials. */
export function publicUrl(value: string): string {
  // Keep the original path, query, fragment, encoding, and URL spelling intact.
  // The prefix also covers malformed historical URLs and relative authorities.
  const redacted = value.replace(/^(\s*(?:[a-z][a-z\d+.-]*:)?\/\/)[^/?#\\]*@/i, '$1');
  if (redacted !== value) return redacted;
  try {
    const url = new URL(value);
    if (!url.username && !url.password) return value;
    url.username = '';
    url.password = '';
    return url.href;
  } catch { return value; }
}

/** Scrub URL userinfo in diagnostics without treating arbitrary text as a secret. */
export function redactUrlCredentialsInText(value: string): string {
  // Consume each whole outer URL so a URL inside its query remains provenance.
  return value.replace(/\b[a-z][a-z\d+.-]*:\/\/[^\s<>"]+/gi, publicUrl);
}
