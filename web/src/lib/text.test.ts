import { describe, expect, it } from "vitest";

import { codePointLength, trimSpace } from "./text";

describe("trimSpace", () => {
  it.each([
    {
      name: "spaces, tabs and line breaks",
      input: " \t\r\n a b \n\t ",
      expected: "a b",
    },
    {
      name: "U+0085 next line",
      input: "\u0085a\u0085",
      expected: "a",
    },
    {
      name: "U+00A0 no-break space",
      input: "\u00a0a\u00a0",
      expected: "a",
    },
    {
      name: "U+3000 ideographic space",
      input: "\u3000a\u3000",
      expected: "a",
    },
    {
      name: "white space only",
      input: " \u0085\u00a0\u3000\t",
      expected: "",
    },
    {
      name: "the empty string",
      input: "",
      expected: "",
    },
  ])("trims $name", ({ input, expected }) => {
    expect(trimSpace(input)).toBe(expected);
  });

  it.each([
    { name: "U+FEFF byte order mark", input: "\ufeffa\ufeff" },
    { name: "U+180E mongolian vowel separator", input: "\u180ea\u180e" },
    { name: "U+200B zero-width space", input: "\u200ba\u200b" },
    { name: "white space inside the text", input: "a \u0085\t b" },
  ])("keeps $name", ({ input }) => {
    expect(trimSpace(input)).toBe(input);
  });
});

describe("codePointLength", () => {
  it.each([
    { name: "the empty string", input: "", expected: 0 },
    { name: "ASCII letters", input: "abc", expected: 3 },
    { name: "Cyrillic letters", input: "достъп", expected: 6 },
    { name: "one emoji outside the BMP", input: "\u{1f44d}", expected: 1 },
    {
      name: "a family emoji joined with zero-width joiners",
      input: "\u{1f468}\u200d\u{1f469}\u200d\u{1f467}",
      expected: 5,
    },
    { name: "a letter and a combining accent", input: "e\u0301", expected: 2 },
    { name: "a lone surrogate", input: "\ud83d", expected: 1 },
  ])("counts $name as $expected", ({ input, expected }) => {
    expect(codePointLength(input)).toBe(expected);
  });
});
