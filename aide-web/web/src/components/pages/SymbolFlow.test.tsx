import { renderToStaticMarkup } from "react-dom/server";
import { expect, it } from "vitest";
import { SymbolFlow, edgePath } from "./SymbolFlow";

it("directs each path from caller to callee through the centered root", () => {
  expect(edgePath("incoming", 0, 3)).toBe("M0 21 C50 21 50 63 100 63");
  expect(edgePath("outgoing", 2, 3)).toBe("M0 63 C50 63 50 105 100 105");
  expect(edgePath("incoming", 0, 1)).toBe("M0 21 C50 21 50 21 100 21");
});

it("bounds the visible edges and leaves non-call references out", () => {
  const callers = Array.from({ length: 12 }, (_, i) => "caller" + i);
  const html = renderToStaticMarkup(
    <SymbolFlow
      graph={{
        root: "run",
        depth: 1,
        nodes: ["run", ...callers].map((name) => ({
          name,
          file: name + ".go",
          line: 7,
          kind: "function",
        })),
        edges: [
          ...callers.map((from) => ({
            from,
            to: "run",
            kind: "call",
            file: "x",
            line: 1,
          })),
          { from: "run", to: "Type", kind: "type_ref", file: "x", line: 2 },
        ],
      }}
      openViewer={() => {}}
    />,
  );
  expect(html.match(/non-scaling-stroke/g)).toHaveLength(6);
  expect(html).toContain("caller0.go:7");
  expect(html).toContain("Next callers");
  expect(html).not.toContain("caller6");
  expect(html).not.toContain("Type");
});
