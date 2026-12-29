// SPDX-License-Identifier: AGPL-3.0-only
import "./platform";
import "../../scenarios/scenarios.compat";
import "../../scenarios/deviceauth.compat";
import { run } from "vitest";

(globalThis as unknown as { __runScenarios: typeof run }).__runScenarios = run;
