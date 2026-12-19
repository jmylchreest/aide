// Keep the editor schema and runtime validator on the same definition.
const string = { type: "string", minLength: 1 };
const id = { ...string, pattern: "^[a-zA-Z][a-zA-Z0-9_-]*$" };
const seconds = { type: "number", exclusiveMinimum: 0 };
const number = { type: "number" };
const object = (properties, required = []) => ({
  type: "object",
  properties,
  required,
  additionalProperties: false,
});
const list = (items, minItems = 1) => ({ type: "array", items, minItems });
const dictionary = (values) => ({
  type: "object",
  propertyNames: id,
  additionalProperties: values,
});
const ref = (name) => ({ $ref: "#/definitions/" + name });
const transition = { enum: ["fade", "slide", "swap", "cut"] };
const color = { ...string, pattern: "^#[0-9a-fA-F]{6}$" };
const theme = object({
  background: color,
  surface: color,
  text: color,
  muted: color,
  accent: color,
  highlight: color,
  border: color,
  font: string,
  mono: string,
  radius: { type: "number", minimum: 0 },
  gap: { type: "number", minimum: 0 },
});
const evidence = object(
  {
    goal: { ...string, pattern: "\\S" },
    retryLater: { type: "boolean" },
    anchor: { ...string, pattern: "\\S" },
    rightIncludes: { ...string, pattern: "\\S" },
  },
  ["goal"],
);
const scalar = { type: ["string", "number", "boolean"] };
const offset = { type: "integer", minimum: 0 };
const dimension = { type: "integer", minimum: 1 };
const unit = { type: "number", minimum: 0, maximum: 100 };
const box = object({ x: unit, y: unit, width: unit, height: unit }, [
  "x",
  "y",
  "width",
  "height",
]);
const style = {
  box: ref("box"),
  color,
  background: color,
  size: seconds,
  align: { enum: ["left", "center", "right"] },
};
function component(type, props, required) {
  return object({ type: { const: type }, ...style, ...props }, [
    "type",
    ...required,
  ]);
}
const parts = [
  component(
    "checklist",
    {
      items: list(
        object(
          { text: string, done: { type: "boolean" }, evidence, after: string },
          ["text"],
        ),
      ),
    },
    ["items"],
  ),
  component(
    "questions",
    {
      items: list(
        object({ question: string, answer: string, evidence, after: string }, [
          "question",
          "answer",
          "after",
        ]),
      ),
    },
    ["items"],
  ),
  component("title", { text: string, eyebrow: string, subtitle: string }, [
    "text",
  ]),
  component("text", { text: string }, ["text"]),
  component("code", { text: string }, ["text"]),
  component("metric", { label: string, value: scalar }, ["label", "value"]),
  component("list", { items: list(string) }, ["items"]),
  component(
    "bars",
    {
      title: string,
      note: string,
      groupBy: { enum: ["directory", "extension"] },
      values: {
        anyOf: [
          id,
          {
            type: "object",
            minProperties: 1,
            additionalProperties: { type: "number", minimum: 0 },
          },
        ],
      },
      limit: { type: "integer", minimum: 1 },
    },
    ["title", "values"],
  ),
];
const pair = { ...list({ type: "string" }, 2), maxItems: 2 };
const actionTypes = {
  run: string,
  type: string,
  paste: string,
  key: string,
  waitFor: string,
  goto: string,
  click: string,
  fill: pair,
  press: pair,
  scroll: number,
  capture: object({ as: id, pattern: string, selector: string }, [
    "as",
    "pattern",
  ]),
  expect: string,
  show: id,
};
const nonnegative = { type: "number", minimum: 0 };
const timing = {
  anyOf: [
    { const: "off" },
    nonnegative,
    object({ wpm: seconds, min: nonnegative, max: seconds }, ["wpm"]),
  ],
};
const pacing = object({
  prompt: timing,
  output: timing,
  revealDelay: nonnegative,
});
const common = {
  pacing,
  seconds,
  timeout: seconds,
  typing: seconds,
  transition,
  when: object({ variable: id, equals: scalar }, ["variable", "equals"]),
};
const action = object({ pane: id, ...common, ...actionTypes }, ["pane"]);
action.oneOf = Object.keys(actionTypes).map((key) => ({ required: [key] }));
const prompts = {
  type: "object",
  propertyNames: { pattern: "^(?!(?:continue|abstain)$)[a-z][a-z0-9_-]*$" },
  additionalProperties: string,
};
const selector = { goal: string, prompts };
const directorBase = {
  timeoutMs: { type: "integer", minimum: 1, maximum: 120000 },
  default: object(selector, ["goal", "prompts"]),
  checkpoints: dictionary(
    object(
      {
        ...selector,
        optionalNext: id,
        chapter: string,
        turn: { type: "integer", minimum: 1 },
        view: string,
        startsWith: string,
      },
      ["chapter", "turn", "view", "startsWith", "goal", "prompts"],
    ),
  ),
};
const backend = (properties, required = []) =>
  object({ ...directorBase, ...properties }, [
    "timeoutMs",
    "checkpoints",
    ...required,
  ]);
const director = {
  oneOf: [
    backend(
      {
        provider: { const: "local" },
        model: string,
        endpoint: {
          ...string,
          pattern: "^http://(127[.]0[.]0[.]1|\\[::1\\])(:[0-9]+)?/",
        },
      },
      ["model"],
    ),
    backend({ provider: { const: "codex" }, model: string }, [
      "provider",
      "model",
    ]),
    backend(
      { provider: { const: "command" }, command: list(string), model: string },
      ["provider", "command"],
    ),
    backend(
      {
        provider: { const: "openai" },
        endpoint: { ...string, pattern: "^https://" },
        model: string,
        apiKeyEnv: { ...string, pattern: "^[A-Za-z_][A-Za-z_0-9]*$" },
        api: { enum: ["chat", "responses"] },
      },
      ["provider", "model", "endpoint"],
    ),
  ],
};
const schema = {
  $schema: "http://json-schema.org/draft-07/schema#",
  title: "DemoStage scenario",
  ...object(
    {
      version: { const: 1 },
      director,
      pacing,
      name: string,
      project: object(
        {
          repository: string,
          ref: string,
          commit: { ...string, pattern: "^[a-f0-9]{40}$" },
        },
        ["repository"],
      ),
      files: {
        type: "object",
        propertyNames: { ...string, pattern: "^[a-zA-Z0-9_-][a-zA-Z0-9._-]*$" },
        additionalProperties: string,
      },
      output: object({
        width: { type: "integer", minimum: 640, multipleOf: 2 },
        height: { type: "integer", minimum: 360, multipleOf: 2 },
        fps: { type: "integer", minimum: 1, maximum: 60 },
      }),
      theme: ref("theme"),
      variables: dictionary(scalar),
      data: dictionary(
        object(
          {
            command: list(string),
            format: { enum: ["json", "text", "paths"] },
          },
          ["command"],
        ),
      ),
      capture: object(
        {
          command: list(string),
          name: id,
          transition,
          labels: dictionary(
            object({
              left: string,
              right: string,
            }),
          ),
        },
        ["name"],
      ),
      branding: { type: "string", pattern: "^[a-z][a-z0-9-]*$" },
      panes: dictionary({
        anyOf: [
          { enum: ["terminal", "browser", "slide", "track"] },
          object(
            {
              type: { const: "static" },
              slide: id,
              frame: { type: "boolean" },
              label: string,
            },
            ["type", "slide"],
          ),
          object(
            {
              type: { const: "video" },
              src: string,
              crop: object(
                { x: offset, y: offset, width: dimension, height: dimension },
                ["x", "y", "width", "height"],
              ),
              frame: { type: "boolean" },
              label: string,
              start: { type: "number", minimum: 0 },
              duration: seconds,
            },
            ["type", "src", "duration"],
          ),
        ],
      }),
      slides: dictionary(
        object({ theme: ref("theme"), components: list(ref("component")) }, [
          "components",
        ]),
      ),
      scenes: list(ref("scene")),
    },
    ["version", "name", "panes", "scenes"],
  ),
  definitions: {
    theme,
    box,
    component: { oneOf: parts },
    action,
    scene: object(
      {
        title: string,
        caption: string,
        layout: list(list(id)),
        columns: list(seconds),
        chapter: { ...string, pattern: "^[0-9]+-[a-z-]+$" },
        aside: id,
        recap: object({ slide: id, seconds }, ["slide", "seconds"]),
        turns: {
          type: "object",
          propertyNames: { pattern: "^[1-9][0-9]*$" },
          additionalProperties: pacing,
        },
        hold: seconds,
        pacing,
        transition,
        steps: list(
          {
            anyOf: [
              ref("action"),
              object({ pause: seconds }, ["pause"]),
              object({ read: string }, ["read"]),
              object({ parallel: list(ref("action"), 2), seconds, pacing }, [
                "parallel",
              ]),
            ],
          },
          0,
        ),
      },
      ["title", "layout", "steps"],
    ),
  },
};
module.exports = schema;
if (require.main === module)
  require("node:fs").writeFileSync(
    require("node:path").join(__dirname, "../demo.schema.json"),
    JSON.stringify(schema, null, 2) + "\n",
  );
