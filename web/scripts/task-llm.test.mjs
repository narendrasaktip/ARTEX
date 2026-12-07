import ts from "typescript";

import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";
import { test } from "node:test";
import vm from "node:vm";

const require = createRequire(import.meta.url);
const React = require("react");
const { renderToStaticMarkup } = require("react-dom/server");
const read = (path) => readFileSync(new URL(`../src/${path}`, import.meta.url), "utf8");
function load(path, dependencies, globals = {}) {
  const exports = {};
  const code = ts.transpileModule(read(path), {
    fileName: path,
    compilerOptions: {
      module: ts.ModuleKind.CommonJS,
      target: ts.ScriptTarget.ES2022,
      jsx: ts.JsxEmit.ReactJSX,
      esModuleInterop: true,
    },
  }).outputText;
  vm.runInNewContext(code, { exports, require: dependencies, ...globals });
  return exports;
}
const t = (key) => key;
const requests = [];
const { api } = load(
  "lib/api.ts",
  (name) => {
    if (name === "@/i18n") return { t };
    if (name === "@/lib/mock/enabled") return { MOCK: false };
    if (name === "@/lib/mock/handler" || name === "@/lib/sse") return {};
    throw new Error(`Unexpected import: ${name}`);
  },
  {
    fetch: async (url, init) => {
      requests.push({ url, body: JSON.parse(init.body) });
      return { ok: true, status: 200, json: async () => ({}) };
    },
  },
);

test("create defaults Pin off; explicit Pin and legacy Rotate retain independent payloads", async () => {
  for (const options of [{}, { llmRotate: true }, { llmPin: true }]) {
    await api.createTask({ description: "test", goal: "test", llmProfileIds: [11, 22], ...options });
    const { body } = requests.at(-1);
    assert.equal(body.llm_pin, options.llmPin ?? false);
    assert.equal(body.llm_rotate, options.llmRotate ?? false);
    assert.deepEqual(body.llm_profile_ids, [11, 22]);
  }
});

test("update preserves old fourth Rotate argument; omitted flags stay absent", async () => {
  await api.updateTaskLLMProfiles("task", [11, 22], 22, true);
  assert.deepEqual(requests.at(-1).body, { llm_profile_ids: [11, 22], active_llm_profile_id: 22, llm_rotate: true });
  await api.updateTaskLLMProfiles("task", [11]);
  assert.deepEqual(requests.at(-1).body, { llm_profile_ids: [11], active_llm_profile_id: null });
  await api.updateTaskLLMProfiles("task", [11, 22], 11, false, true);
  assert.deepEqual(requests.at(-1).body, {
    llm_profile_ids: [11, 22],
    active_llm_profile_id: 11,
    llm_rotate: false,
    llm_pin: true,
  });
});

test("three modes clear competing flags; Pin maps stable slots modulo profile count", () => {
  let selector;
  const passthrough = ({ children }) =>
    React.createElement("div", null, typeof children === "function" ? null : children);
  const { TaskLLMProfileChain } = load("components/task-llm-profile-chain.tsx", (name) => {
    if (name === "react" || name === "react/jsx-runtime") return require(name);
    if (name === "@/i18n") return { t };
    if (name === "@/lib/api") return { api: {} }; // SSR never runs network effects.
    return new Proxy(
      {},
      {
        get: (_, key) =>
          key === "Select"
            ? (props) => {
                selector = props;
                return React.createElement(passthrough, props);
              }
            : passthrough,
      },
    );
  });
  const flags = {};
  const html = renderToStaticMarkup(
    React.createElement(TaskLLMProfileChain, {
      pin: true,
      workerCount: 3,
      profiles: [
        { id: "11", name: "Alpha", model: "a" },
        { id: "22", name: "Beta", model: "b" },
      ],
      value: ["11", "22"],
      onValueChange() {
        /* Selection changes are not exercised by this render test. */
      },
      onRotateChange: (value) => {
        flags.rotate = value;
      },
      onPinChange: (value) => {
        flags.pin = value;
      },
    }),
  );
  assert.equal(selector.value, "pin");
  for (const mode of ["failover", "rotate", "pin"]) {
    selector.onValueChange(mode);
    assert.deepEqual(flags, { rotate: mode === "rotate", pin: mode === "pin" });
  }
  for (const label of [
    "work#1 → Alpha",
    "work#2 → Beta",
    "work#3 → Alpha",
    "No cross-profile failover",
    "every slot using that profile",
    "Other roles retain",
  ]) {
    assert.ok(html.includes(label), label);
  }
});
