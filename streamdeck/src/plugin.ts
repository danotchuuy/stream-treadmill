import streamDeck from "@elgato/streamdeck";

import { registerActions } from "./actions";
import { app } from "./app";

streamDeck.logger.setLevel("info");
registerActions();
void app.run();
streamDeck.connect();
