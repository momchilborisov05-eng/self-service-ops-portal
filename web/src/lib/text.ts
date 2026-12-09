// Text helpers that agree with the Go API. The app trims and counts text
// with these two and never with String.prototype.trim or .length: trim()
// removes U+FEFF and keeps U+0085, Go's strings.TrimSpace does the opposite,
// and .length counts UTF-16 units where Go counts code points.

const OUTER_WHITE_SPACE = /^\p{White_Space}+|\p{White_Space}+$/gu;

/** Removes leading and trailing white space, as Go's strings.TrimSpace does. */
export function trimSpace(text: string): string {
  return text.replace(OUTER_WHITE_SPACE, "");
}

/** The number of Unicode code points, as Go's utf8.RuneCountInString counts. */
export function codePointLength(text: string): number {
  return Array.from(text).length;
}
