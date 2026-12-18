// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { FindingsPage } from "./FindingsPage";

const rows = [
  {
    id: "R1",
    analyzer: "review",
    category: "mcp",
    title: "Missing deadline",
    decision: "client-timeout",
    evidence: "Unbounded <call>",
    file_path: "client.go",
    line: 5,
    severity: "warning",
  },
  {
    id: "S1",
    analyzer: "todos",
    category: "todo",
    title: "Scanner result",
    file_path: "main.go",
    line: 2,
    severity: "info",
  },
];
let container: HTMLDivElement;
let root: Root;
const response = (findings = rows) => Response.json({ findings });
const request = vi.fn(async (_url: string) => response());

beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.stubGlobal("fetch", request);
  container = document.createElement("div");
  root = createRoot(container);
});
afterEach(async () => {
  await act(async () => root.unmount());
  request.mockClear();
  vi.unstubAllGlobals();
});

async function render(query = "") {
  await act(async () =>
    root.render(
      <MemoryRouter initialEntries={["/project~abc/findings?q=" + query]}>
        <Routes>
          <Route path="/:project/findings" element={<FindingsPage />} />
        </Routes>
      </MemoryRouter>,
    ),
  );
  return container.innerHTML;
}
it("keeps review evidence separate from scanner results", async () => {
  const html = await render();
  expect(html).toContain("Scanner result");
  expect(html).toContain("MCP");
  expect(html).toContain("Decision · client-timeout");
  expect(html).toContain("Unbounded &lt;call&gt;");
  expect(html.match(/Review evidence/g)).toHaveLength(1);
});

it.each(["client-timeout", "unbounded"])(
  "filters reviews by %s",
  async (query) => {
    const html = await render(query);
    expect(html).toContain("Missing deadline");
    expect(html).not.toContain("Scanner result");
  },
);

it("keeps the accepted review when an older filter request finishes last", async () => {
  await render();
  const select = container.querySelector<HTMLSelectElement>(
    'select[aria-label="All sources"]',
  )!;
  let finish!: (value: Response) => void;
  request.mockImplementationOnce(
    () =>
      new Promise<Response>((resolve) => {
        finish = resolve;
      }),
  );
  await act(async () => {
    select.value = "review";
    select.dispatchEvent(new Event("change", { bubbles: true }));
  });
  request.mockResolvedValueOnce(
    Response.json({ findings: [{ ...rows[0], accepted: true }] }),
  );
  await act(async () =>
    container
      .querySelector<HTMLButtonElement>(
        'button[title="Accepted findings hidden"]',
      )!
      .click(),
  );
  const url = new URL(request.mock.calls.at(-1)![0]);
  expect(url.pathname).toBe("/api/instances/project~abc/findings");
  expect(url.searchParams.get("include_accepted")).toBe("true");
  expect(url.searchParams.get("analyzer")).toBe("review");
  await act(async () => finish(response([])));
  expect(container.querySelector("article")?.textContent).toContain("Accepted");
  expect(container.querySelector("article")?.textContent).toContain(
    "Unbounded <call>",
  );
});
