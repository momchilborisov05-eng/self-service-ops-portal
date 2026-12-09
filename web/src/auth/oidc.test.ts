import { describe, expect, it, vi } from "vitest";

import { getAuthMode, getOidcSettings, mapOidcUser } from "./oidc";

const EXPIRES_AT = 1_900_000_000;

describe("mapOidcUser", () => {
  it("reads the groups from profile.groups", () => {
    const session = mapOidcUser({
      access_token: "access-token",
      expires_at: EXPIRES_AT,
      profile: {
        sub: "u-carol",
        name: "Carol Dimitrova",
        groups: ["admins"],
      },
    });

    expect(session).toEqual({
      token: "access-token",
      sub: "u-carol",
      name: "Carol Dimitrova",
      groups: ["admins"],
      expiresAt: EXPIRES_AT * 1000,
    });
  });

  it("reads the claim that groupsClaim names", () => {
    const session = mapOidcUser(
      {
        access_token: "access-token",
        expires_at: EXPIRES_AT,
        profile: {
          sub: "u-bob",
          name: "Bob Ivanov",
          groups: ["admins"],
          "cognito:groups": ["approvers"],
        },
      },
      "cognito:groups",
    );

    expect(session.groups).toEqual(["approvers"]);
  });

  it("gives no groups when the claim is missing", () => {
    const session = mapOidcUser({
      access_token: "access-token",
      expires_at: EXPIRES_AT,
      profile: { sub: "u-alice", name: "Alice Petrova" },
    });

    expect(session.groups).toEqual([]);
  });

  it.each([
    { name: "a string", groups: "admins" },
    { name: "a list with a number in it", groups: ["admins", 7] },
  ])("gives no groups when the claim is $name", ({ groups }) => {
    const session = mapOidcUser({
      access_token: "access-token",
      expires_at: EXPIRES_AT,
      profile: { sub: "u-alice", groups },
    });

    expect(session.groups).toEqual([]);
  });

  it("falls back to sub when the profile has no name", () => {
    const session = mapOidcUser({
      access_token: "access-token",
      expires_at: EXPIRES_AT,
      profile: { sub: "u-alice" },
    });

    expect(session.name).toBe("u-alice");
  });

  it("throws when the profile has no sub", () => {
    expect(() =>
      mapOidcUser({
        access_token: "access-token",
        expires_at: EXPIRES_AT,
        profile: { name: "Nobody" },
      }),
    ).toThrow(Error);
  });

  it("throws when expires_at is missing", () => {
    expect(() =>
      mapOidcUser({
        access_token: "access-token",
        profile: { sub: "u-alice" },
      }),
    ).toThrow(Error);
  });
});

describe("getAuthMode", () => {
  it("is demo when VITE_AUTH_MODE is not set", () => {
    expect(getAuthMode()).toBe("demo");
  });

  it("is oidc when VITE_AUTH_MODE is oidc", () => {
    vi.stubEnv("VITE_AUTH_MODE", "oidc");

    expect(getAuthMode()).toBe("oidc");
  });

  it("is demo for any other value", () => {
    vi.stubEnv("VITE_AUTH_MODE", "OIDC ");

    expect(getAuthMode()).toBe("demo");
  });
});

describe("getOidcSettings", () => {
  it("is null without an authority and a client id", () => {
    expect(getOidcSettings()).toBeNull();

    vi.stubEnv("VITE_OIDC_AUTHORITY", "https://idp.example");
    expect(getOidcSettings()).toBeNull();

    vi.stubEnv("VITE_OIDC_AUTHORITY", "");
    vi.stubEnv("VITE_OIDC_CLIENT_ID", "ops-portal");
    expect(getOidcSettings()).toBeNull();
  });

  it("reads the authority and the client id, with groups as the default claim", () => {
    vi.stubEnv("VITE_OIDC_AUTHORITY", "https://idp.example");
    vi.stubEnv("VITE_OIDC_CLIENT_ID", "ops-portal");

    expect(getOidcSettings()).toEqual({
      authority: "https://idp.example",
      clientId: "ops-portal",
      groupsClaim: "groups",
    });
  });

  it("reads the groups claim from VITE_OIDC_GROUPS_CLAIM", () => {
    vi.stubEnv("VITE_OIDC_AUTHORITY", "https://idp.example");
    vi.stubEnv("VITE_OIDC_CLIENT_ID", "ops-portal");
    vi.stubEnv("VITE_OIDC_GROUPS_CLAIM", "cognito:groups");

    expect(getOidcSettings()?.groupsClaim).toBe("cognito:groups");
  });
});
