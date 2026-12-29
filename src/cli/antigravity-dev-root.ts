// Explicit development hooks may run inside a staged native plugin, where
// PLUGIN_ROOT names the read-only bundle rather than this checkout.
import { getRunningPluginRoot } from "../lib/plugin-version.js";

process.env.AIDE_DEV_ROOT = getRunningPluginRoot();
