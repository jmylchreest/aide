import { NavLink, useLocation, useNavigate } from "react-router-dom";
import { cn } from "@/lib/utils";
import {
  Activity,
  Brain,
  GitFork,
  MessageSquare,
  Code2,
  AlertTriangle,
  Map,
  Coins,
  History,
  Radio,
  Inbox,
  Sparkles,
  Network,
} from "lucide-react";

interface NavItem {
  to: string;
  label: string;
  icon: typeof Activity;
}

interface NavGroup {
  label: string;
  items: NavItem[];
}

// Groups are functional: Project (overview), Knowledge (durable memory
// surface), Coordination (live agent activity), Code (codebase intel),
// Telemetry (raw observability). Adjust here when adding pages.
const navGroups: NavGroup[] = [
  {
    label: "Project",
    items: [{ to: "status", label: "Status", icon: Activity }],
  },
  {
    label: "Knowledge",
    items: [
      { to: "memories", label: "Memories", icon: Brain },
      { to: "decisions", label: "Decisions", icon: GitFork },
      { to: "instincts", label: "Instincts", icon: Sparkles },
    ],
  },
  {
    label: "Code",
    items: [
      { to: "code", label: "Symbols", icon: Code2 },
      { to: "findings", label: "Findings", icon: AlertTriangle },
      { to: "survey", label: "Survey", icon: Map },
    ],
  },
  {
    label: "Coordination",
    items: [
      { to: "messages", label: "Messages", icon: MessageSquare },
      { to: "swarm", label: "Swarm", icon: Network },
    ],
  },
  {
    label: "Activity",
    items: [
      { to: "sessions", label: "Sessions", icon: History },
      { to: "tokens", label: "Accounting", icon: Coins },
      { to: "observe", label: "Observe", icon: Radio },
      { to: "injections", label: "Injections", icon: Inbox },
    ],
  },
];

interface SidebarProps {
  project: string;
}

export function Sidebar({ project }: SidebarProps) {
  const location = useLocation();
  const navigate = useNavigate();
  const route = location.pathname.split("/").pop() ?? "";
  return (
    <aside className="w-full md:w-[170px] shrink-0 md:pr-3 md:border-r border-aide-border md:mr-6 md:sticky md:top-16 pt-1 mb-3 md:mb-0">
      <select
        aria-label="Project view"
        value={route}
        onChange={(event) =>
          navigate(
            `/instances/${encodeURIComponent(project)}/${event.target.value}`,
          )
        }
        className="md:hidden w-full bg-aide-surface border border-aide-border rounded px-3 py-2 text-xs text-aide-text"
      >
        {["state", "tasks"].includes(route) && (
          <option value={route}>
            {route === "state" ? "Agent state" : "Shared tasks"}
          </option>
        )}
        {navGroups.map((group) => (
          <optgroup key={group.label} label={group.label}>
            {group.items.map((item) => (
              <option key={item.to} value={item.to}>
                {item.label}
              </option>
            ))}
          </optgroup>
        ))}
      </select>
      <div className="hidden md:block">
        {navGroups.map((group) => (
          <div key={group.label} className="mb-3 last:mb-0">
            <div className="px-2.5 mb-1 text-[10px] font-semibold uppercase tracking-wider text-aide-text-dim">
              {group.label}
            </div>
            {group.items.map(({ to, label, icon: Icon }) => (
              <NavLink
                key={to}
                to={`/instances/${encodeURIComponent(project)}/${to}`}
                className={({ isActive }) =>
                  cn(
                    "flex items-center gap-2 px-2.5 py-1.5 mb-0.5 rounded-sm text-xs font-normal transition-all",
                    isActive
                      ? "bg-aide-accent/10 text-aide-accent font-semibold"
                      : "text-aide-text-muted hover:bg-aide-accent/5 hover:text-aide-text",
                  )
                }
              >
                <Icon className="w-3.5 h-3.5" />
                {label}
              </NavLink>
            ))}
          </div>
        ))}
      </div>
    </aside>
  );
}
