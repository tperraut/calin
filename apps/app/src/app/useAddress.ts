import { useLocation } from "@solidjs/router";
import { createMemo, type Accessor } from "solid-js";
import { parseAddress, type Address } from "./address";

/** Where the user is, read from the URL (address.ts). */
export function useAddress(): Accessor<Address> {
  const location = useLocation();
  return createMemo(() => parseAddress(location.pathname, location.search));
}
