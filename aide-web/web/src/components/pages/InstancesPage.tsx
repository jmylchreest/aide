import { FilterBar } from "../shared/FilterBar";
import { matchFields } from "@/lib/review";
import { Link } from "react-router-dom";
import { api } from "@/lib/api";
import { useApi } from "@/hooks/use-api";
import { useState } from "react";
import { StatusBadge } from "../shared/StatusBadge";
import type { InstanceInfo } from "@/lib/types";
import { PathLabel } from "../shared/PathLabel";

/** Estate relationships derived from anchor-chain parents. */
/** One node in the estate forest: an instance plus its nested children. */
interface EstateNode {
  inst: InstanceInfo;
  children: EstateNode[];
}

/** Separator-tolerant path key for matching roots across platforms. */
function normPath(p: string): string {
  return p.replace(/\\/g, "/").replace(/\/+$/, "");
}

/**
 * Build estate trees from parents[0] containment among known instances.
 * An instance with only surveyed (daemon-less) subprojects is still an
 * estate root — those render as leaf rows inside EstateTreeNode.
 */
function buildEstateForest(
  instances: InstanceInfo[],
  sort: (a: InstanceInfo, b: InstanceInfo) => number,
): EstateNode[] {
  const byRoot = new Map(instances.map((i) => [i.project_root, i]));
  const childrenOf = new Map<string, InstanceInfo[]>();
  for (const i of instances) {
    const parentRoot = i.parents?.[0];
    if (parentRoot && byRoot.has(parentRoot)) {
      const list = childrenOf.get(parentRoot) ?? [];
      list.push(i);
      childrenOf.set(parentRoot, list);
    }
  }

  const build = (inst: InstanceInfo): EstateNode => ({
    inst,
    children: (childrenOf.get(inst.project_root) ?? []).sort(sort).map(build),
  });

  return instances
    .filter((i) => !(i.parents?.[0] && byRoot.has(i.parents[0])))
    .sort(sort)
    .map(build);
}

function EstateTreeNode({
  node,
  depth,
  knownRoots,
  remove,
}: {
  node: EstateNode;
  depth: number;
  knownRoots: Set<string>;
  remove: (slug: string) => void;
}) {
  const { inst } = node;
  const online = inst.status === "connected";
  // Surveyed children that are NOT registered instances: daemon-less
  // nodes the survey knows about but the registry doesn't.
  const surveyed = (inst.subprojects ?? []).filter(
    (s) =>
      s.path && !knownRoots.has(normPath(`${inst.project_root}/${s.path}`)),
  );
  return (
    <>
      <tr>
        <td style={{ paddingLeft: 12 + depth * 23 }}>
          {depth > 0 && <span className="text-aide-text-dim">└─ </span>}
          {online ? (
            <Link
              className="text-aide-accent"
              to={"/instances/" + encodeURIComponent(inst.slug) + "/status"}
            >
              {inst.project_name}
            </Link>
          ) : (
            inst.project_name
          )}
        </td>
        <td>
          <StatusBadge status={inst.status} /> {inst.status}
        </td>
        <td>{inst.version}</td>
        <td>
          <PathLabel path={inst.project_root} />
        </td>
        <td>
          {online ? (
            <Link
              to={"/instances/" + encodeURIComponent(inst.slug) + "/status"}
            >
              Open →
            </Link>
          ) : (
            <button
              disabled={inst.status === "connecting"}
              onClick={() => {
                if (
                  confirm(
                    "Remove " + inst.project_name + " from the instance list?",
                  )
                )
                  remove(inst.slug);
              }}
            >
              Remove
            </button>
          )}
        </td>
      </tr>
      {node.children.map((child) => (
        <EstateTreeNode
          key={child.inst.slug}
          node={child}
          depth={depth + 1}
          knownRoots={knownRoots}
          remove={remove}
        />
      ))}
      {surveyed.map((child) => (
        <tr key={child.path} className="text-aide-text-muted">
          <td style={{ paddingLeft: 12 + (depth + 1) * 23 }}>
            └─ {child.name}
          </td>
          <td>Surveyed</td>
          <td>—</td>
          <td>{child.path}</td>
          <td>{child.has_store ? "Local store" : "No store"}</td>
        </tr>
      ))}
    </>
  );
}
export function InstancesPage() {
  const {
    data: instances,
    loading,
    error,
    refresh,
  } = useApi(() => api.listInstances());

  const handleRemove = async (project: string) => {
    try {
      await api.deleteInstance(project);
      refresh();
    } catch (e) {
      alert(`Failed to remove: ${e instanceof Error ? e.message : e}`);
    }
  };

  const keys = ["project_name", "status", "version", "project_root"] as const;
  const [order, setOrder] = useState<(typeof keys)[number]>("project_name");
  const [dir, flip] = useState(1);
  const known = new Set(instances?.map((x) => normPath(x.project_root)));
  const [query, search] = useState(""),
    [status, filter] = useState("");
  const visible = (instances ?? []).filter(
    (i) =>
      (!status || i.status === status) &&
      matchFields(query, [i.project_name, i.project_root, i.version, i.status]),
  );
  const forest = buildEstateForest(
    visible,
    (a, b) => dir * a[order].localeCompare(b[order]),
  );
  return (
    <>
      <h2 className="mb-3">Projects</h2>
      <FilterBar
        query={query}
        onQueryChange={search}
        placeholder="Search projects, paths or versions"
        dropdowns={[
          {
            value: status,
            onChange: filter,
            placeholder: "All projects",
            options: ["connected", "idle", "connecting", "disconnected"].map(
              (value) => ({ value, label: value }),
            ),
          },
        ]}
      />
      {loading && <p>Loading…</p>}
      {error && <p>{error}</p>}
      <div className="overflow-x-auto mt-4">
        <table className="w-full text-left [&_td]:p-2 [&_th]:p-2 [&_tr]:border-b [&_tr]:border-aide-border [&_td]:whitespace-nowrap">
          <thead>
            <tr>
              {keys.map((k, i) => (
                <th
                  key={k}
                  aria-sort={
                    k !== order
                      ? "none"
                      : dir === 1
                        ? "ascending"
                        : "descending"
                  }
                >
                  <button
                    onClick={() => {
                      flip(order === k ? -dir : 1);
                      setOrder(k);
                    }}
                  >
                    {["Project", "Status", "Version", "Path"][i]}
                    {k === order ? (dir === 1 ? " ↑" : " ↓") : ""}
                  </button>
                </th>
              ))}
              <th>Actions</th>
            </tr>
          </thead>
          <tbody>
            {forest.map((n) => (
              <EstateTreeNode
                key={n.inst.slug}
                node={n}
                knownRoots={known}
                depth={0}
                remove={handleRemove}
              />
            ))}
          </tbody>
        </table>
      </div>
      {!loading && !error && !instances?.length && (
        <p>No projects registered. Start AIDE in a project to see it here.</p>
      )}
    </>
  );
}
