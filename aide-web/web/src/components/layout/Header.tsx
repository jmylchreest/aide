import { useEffect, useRef, useState } from "react";
import { Link, useParams, useNavigate, useLocation } from "react-router-dom";
import { api } from "@/lib/api";
import type { InstanceInfo } from "@/lib/types";

import { mountAideWordmark } from "../../../../../contrib/fonts/wordmark.js";
import font from "../../../../../contrib/fonts/aide-dots.json";

function Wordmark() {
  const ref = useRef<HTMLSpanElement>(null);
  const home = useLocation().pathname === "/";
  useEffect(() => {
    const brand = ref.current;
    if (!brand) return;
    const colours = getComputedStyle(brand)
      .getPropertyValue("--aide-spectrum")
      .trim()
      .split(/\s+/);
    const wordmark = mountAideWordmark(brand, font, home, colours);
    return () => wordmark.destroy();
  }, [home]);

  return <span id="brand" ref={ref} />;
}

export function Header() {
  const navigate = useNavigate();
  const [instances, setInstances] = useState<InstanceInfo[]>([]);
  const [version, setVersion] = useState<string>("");
  const { project: activeProject } = useParams<{ project: string }>();

  useEffect(() => {
    api
      .getVersion()
      .then(setVersion)
      .catch(() => {});
  }, []);

  useEffect(() => {
    const fetch = () =>
      api
        .listInstances()
        .then((list) =>
          setInstances(
            [...list].sort((a, b) =>
              a.project_name.localeCompare(b.project_name),
            ),
          ),
        )
        .catch(console.error);
    fetch();
    const id = setInterval(fetch, 5000);
    return () => clearInterval(id);
  }, []);

  const location = useLocation();
  const active = instances.filter((i) => i.status === "connected");
  const selected = active.find(
    (i) =>
      i.slug === activeProject ||
      i.worktrees?.some((w) => w.slug === activeProject) ||
      i.project_name === activeProject,
  );
  return (
    <header className="w-full border-b border-aide-border mb-6 bg-aide-bg/95 backdrop-blur-md sticky top-0 z-50">
      <nav className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1 min-h-12 px-3 sm:px-6 py-2">
        <Link to="/" aria-label="AIDE home" className="signature">
          <Wordmark />
          {version && (
            <span id="version" title={version}>
              v{version}
            </span>
          )}
        </Link>

        <div className="flex flex-wrap min-w-0 max-w-full items-center gap-2 whitespace-nowrap">
          <Link className="px-3" to="/">
            Projects
          </Link>
          <select
            aria-label="Active project"
            value={selected?.slug ?? ""}
            onChange={(e) =>
              navigate(
                "/instances/" + encodeURIComponent(e.target.value) + "/status",
              )
            }
          >
            <option value="" disabled>
              {activeProject ? activeProject + " · offline" : "Active projects"}
            </option>
            {active.map((i) => (
              <option key={i.slug} value={i.slug}>
                {[i.project_name, i.checkout, i.ref]
                  .filter(Boolean)
                  .join(" · ")}
                {active.some(
                  (x) =>
                    x.slug !== i.slug &&
                    x.project_name === i.project_name &&
                    x.ref === i.ref &&
                    x.checkout === i.checkout,
                ) && " · " + i.project_root}
              </option>
            ))}
          </select>
          {selected && !!selected.worktrees?.length && (
            <select
              aria-label="Worktree"
              value={
                selected.worktrees?.some((w) => w.slug === activeProject)
                  ? activeProject
                  : selected.slug
              }
              onChange={(e) =>
                navigate(
                  location.pathname.replace(
                    /^(\/instances\/)[^/]+/,
                    (_, prefix) => prefix + encodeURIComponent(e.target.value),
                  ) + location.search,
                )
              }
            >
              <option value={selected.slug}>
                {selected.ref || "Primary checkout"}
              </option>
              {selected.worktrees.map((w) => (
                <option key={w.slug} value={w.slug} title={w.root}>
                  {w.ref || w.root}
                  {w.indexed ? "" : " · not indexed"}
                </option>
              ))}
            </select>
          )}
          <Link
            to="/search"
            className="px-2.5 py-1.5 rounded-sm text-xs font-medium text-aide-text-muted hover:text-aide-text hover:bg-aide-surface-hover transition-all"
          >
            Search all projects
          </Link>
        </div>
      </nav>
    </header>
  );
}
