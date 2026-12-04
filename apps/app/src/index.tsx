/* @refresh reload */
import { render } from "@solidjs/web";
import "./index.css";
import { Router } from "./app/router";

const root = document.getElementById("root");
if (!root) throw new Error("index.html has no #root element");

render(() => <Router>{(props) => props.children}</Router>, root);
