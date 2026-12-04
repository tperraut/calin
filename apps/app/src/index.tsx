/* @refresh reload */
import { createApi } from "@calin/client/api/http";
import { createSocket } from "@calin/client/api/socket";
import { render } from "@solidjs/web";
import "./index.css";
import { createAppData } from "./app/data";
import { Router } from "./app/router";
import { Shell } from "./app/Shell";

const root = document.getElementById("root");
if (!root) throw new Error("index.html has no #root element");

const data = createAppData(
  createApi(),
  createSocket({
    onServerError: (message) => console.warn(`calin: the server rejected a frame: ${message}`),
  }),
);

render(() => <Router>{(props) => <Shell data={data}>{props.children}</Shell>}</Router>, root);
