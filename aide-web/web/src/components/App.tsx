import { ProjectSessionsPage } from "./pages/ProjectSessionsPage";
import { BrowserRouter, Routes, Route, Navigate } from "react-router-dom";
import { ClipboardProvider } from "@/context/ClipboardContext";
import { AppLayout } from "./layout/AppLayout";
import { InstancesPage } from "./pages/InstancesPage";
import { StatusPage } from "./pages/StatusPage";
import { MemoriesPage } from "./pages/MemoriesPage";
import { DecisionsPage } from "./pages/DecisionsPage";
import { MessagesPage } from "./pages/MessagesPage";
import { CodePage } from "./pages/CodePage";
import { FindingsPage } from "./pages/FindingsPage";
import { SurveyPage } from "./pages/SurveyPage";
import { TokensPage } from "./pages/TokensPage";
import { ObservePage } from "./pages/ObservePage";
import { InjectionLogPage } from "./pages/InjectionLogPage";
import { InstinctsPage } from "./pages/InstinctsPage";
import { SwarmPage } from "./pages/SwarmPage";
import { SearchPage } from "./pages/SearchPage";

export default function App() {
  return (
    <ClipboardProvider>
      <BrowserRouter>
        <Routes>
          <Route element={<AppLayout />}>
            <Route index element={<InstancesPage />} />
            <Route path="search" element={<SearchPage />} />
            <Route path="instances/:project">
              <Route path="status" element={<StatusPage />} />
              <Route path="memories" element={<MemoriesPage />} />
              <Route path="decisions" element={<DecisionsPage />} />
              <Route
                path="tasks"
                element={<Navigate replace to="../swarm?view=tasks" />}
              />
              <Route path="messages" element={<MessagesPage />} />
              <Route
                path="state"
                element={<Navigate replace to="../swarm?view=state" />}
              />
              <Route path="code" element={<CodePage />} />
              <Route path="findings" element={<FindingsPage />} />
              <Route path="survey" element={<SurveyPage />} />
              <Route path="sessions" element={<ProjectSessionsPage />} />
              <Route path="tokens" element={<TokensPage />} />
              <Route path="observe" element={<ObservePage />} />
              <Route path="injections" element={<InjectionLogPage />} />
              <Route path="instincts" element={<InstinctsPage />} />
              <Route path="swarm" element={<SwarmPage />} />
            </Route>
          </Route>
        </Routes>
      </BrowserRouter>
    </ClipboardProvider>
  );
}
