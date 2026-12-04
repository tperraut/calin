import { describe, expect, it } from "vite-plus/test";
import { signInUrl } from "./signIn";

const at = (pathname: string, search = "") => signInUrl({ pathname, search });

describe("signInUrl", () => {
  it("comes back to the current path and query", () => {
    expect(at("/")).toBe("/auth/login?next=%2F");
    expect(at("/settings")).toBe("/auth/login?next=%2Fsettings");
    expect(at("/tasks/abc/changes")).toBe("/auth/login?next=%2Ftasks%2Fabc%2Fchanges");
    expect(at("/tasks/abc/editor", "?file=web%2Fsrc%2Fa.ts&x=1")).toBe(
      "/auth/login?next=%2Ftasks%2Fabc%2Feditor%3Ffile%3Dweb%252Fsrc%252Fa.ts%26x%3D1",
    );
  });

  it("never names another origin", () => {
    expect(at("//evil.example/steal")).toBe("/auth/login?next=%2F");
    expect(at("/\\evil.example")).toBe("/auth/login?next=%2F");
    expect(at("https://evil.example/")).toBe("/auth/login?next=%2F");
    // A query is only ever part of the encoded `next`, never a parameter of its own.
    expect(at("/", "?next=https://evil.example")).toBe(
      "/auth/login?next=%2F%3Fnext%3Dhttps%3A%2F%2Fevil.example",
    );
  });
});
