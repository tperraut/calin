import { describe, expect, it } from "vite-plus/test";
import { DEPLOYMENTS_AVAILABLE, deployedOf } from "./deployments";

describe("deployments", () => {
  it("are not known until the server has them: no value is invented", () => {
    expect(DEPLOYMENTS_AVAILABLE).toBe(false);
    expect(deployedOf({ repo_id: "api", number: 412 })).toBeUndefined();
  });
});
