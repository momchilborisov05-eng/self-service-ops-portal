import { http, HttpResponse } from "msw";
import { describe, expect, it } from "vitest";

import { bob, idpUsers, tokenFor } from "../test/fixtures";
import { server } from "../test/server";
import { demoToken, listDemoUsers } from "./demo";

const USERS_FAILED = "Could not load the demo users.";
const TOKEN_FAILED = "Could not sign in. Try again.";

describe("listDemoUsers", () => {
  it("returns the users of the token issuer", async () => {
    await expect(listDemoUsers()).resolves.toEqual(idpUsers);
  });

  it.each([
    ["the issuer answers 500", () => new HttpResponse(null, { status: 500 })],
    ["the issuer cannot be reached", () => HttpResponse.error()],
    ["the body is not JSON", () => new HttpResponse("<html>", { status: 200 })],
    ["the body is not a list", () => HttpResponse.json({ users: [] })],
    [
      "a user has no name",
      () => HttpResponse.json([{ username: "alice", groups: [] }]),
    ],
    [
      "a user has an empty username",
      () => HttpResponse.json([{ username: "", name: "Nobody", groups: [] }]),
    ],
    [
      "a user's groups are not a list of strings",
      () => HttpResponse.json([{ username: "bob", name: "Bob", groups: [1] }]),
    ],
  ])("fails with one plain message when %s", async (_name, answer) => {
    server.use(http.get("/idp/users", answer));

    await expect(listDemoUsers()).rejects.toThrow(USERS_FAILED);
  });
});

describe("demoToken", () => {
  it("posts the username as a form and returns the access token", async () => {
    const token = tokenFor(bob);
    const seen: { contentType: string | null; body: string }[] = [];
    server.use(
      http.post("/idp/token", async ({ request }) => {
        seen.push({
          contentType: request.headers.get("Content-Type"),
          body: await request.text(),
        });
        return HttpResponse.json({
          access_token: token,
          token_type: "Bearer",
          expires_in: 3600,
        });
      }),
    );

    await expect(demoToken("bob")).resolves.toBe(token);

    expect(seen).toHaveLength(1);
    expect(seen[0]?.contentType).toMatch(/^application\/x-www-form-urlencoded/);
    expect(seen[0]?.body).toBe("username=bob");
  });

  it.each([
    [
      "the issuer does not know the user",
      () => HttpResponse.json({ error: "invalid_request" }, { status: 400 }),
    ],
    ["the issuer cannot be reached", () => HttpResponse.error()],
    ["the body is not JSON", () => new HttpResponse("oops", { status: 200 })],
    ["the body has no token", () => HttpResponse.json({ token_type: "Bearer" })],
    ["the token is empty", () => HttpResponse.json({ access_token: "" })],
    ["the token is not a string", () => HttpResponse.json({ access_token: 7 })],
  ])("fails with one plain message when %s", async (_name, answer) => {
    server.use(http.post("/idp/token", answer));

    await expect(demoToken("bob")).rejects.toThrow(TOKEN_FAILED);
  });
});
