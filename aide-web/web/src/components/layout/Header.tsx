import { useEffect, useState } from "react";
import { Link, useParams, useNavigate } from "react-router-dom";
import { api } from "@/lib/api";
import type { InstanceInfo } from "@/lib/types";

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

  const active = instances.filter((i) => i.status === "connected");
  return (
    <header className="w-full border-b border-aide-border mb-6 bg-aide-bg/95 backdrop-blur-md sticky top-0 z-50">
      <nav className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1 min-h-12 px-3 sm:px-6 py-2">
        <Link
          to="/"
          className="min-w-0 font-mono font-bold text-sm text-aide-text hover:text-aide-accent transition-colors [overflow-wrap:anywhere]"
        >
          <span className="aide-brand">AIDE</span>
          {version && (
            <span className="ml-1.5 text-[10px] font-normal text-aide-text-dim">
              v{version}
            </span>
          )}
        </Link>

        <div className="flex min-w-0 max-w-full items-center gap-2 whitespace-nowrap">
          <Link className="px-3" to="/">
            Projects
          </Link>
          <select
            aria-label="Active project"
            value={
              active.find(
                (i) =>
                  i.slug === activeProject || i.project_name === activeProject,
              )?.slug ?? ""
            }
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
                {i.project_name}
                {active.filter((x) => x.project_name === i.project_name)
                  .length > 1
                  ? " · " + i.slug
                  : ""}
              </option>
            ))}
          </select>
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
