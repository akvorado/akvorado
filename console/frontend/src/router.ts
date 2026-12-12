// SPDX-FileCopyrightText: 2022 Free Mobile
// SPDX-License-Identifier: AGPL-3.0-only

import { nextTick } from "vue";
import { createRouter, createWebHistory } from "vue-router";
import {
  HomeIcon,
  BookOpenIcon,
  PresentationChartLineIcon,
} from "@heroicons/vue/solid";
import { usePreferredReducedMotion } from "@vueuse/core";
import HomePage from "@/views/HomePage.vue";
import VisualizePage from "@/views/VisualizePage.vue";
import DocumentationPage from "@/views/DocumentationPage.vue";
import ErrorPage from "@/views/ErrorPage.vue";

declare module "vue-router" {
  interface RouteMeta {
    title: string;
    notAuthenticated?: boolean;
  }
}

// Read the base path from the <base> HTML tag injected by the server.
// Falls back to "/" when no prefix is configured.
const base = document.querySelector("base")?.getAttribute("href") ?? "/";

const router = createRouter({
  history: createWebHistory(base),
  routes: [
    {
      path: "/",
      name: "Home",
      component: HomePage,
      meta: { title: "Home" },
    },
    {
      path: "/visualize",
      name: "Visualize",
      component: VisualizePage,
      meta: { title: "Visualize" },
    },
    {
      path: "/visualize/:state",
      name: "VisualizeWithState",
      component: VisualizePage,
      meta: { title: "Visualize" },
      props: (route) => ({ routeState: route.params.state }),
    },
    {
      path: "/docs",
      redirect: "/docs/intro",
    },
    {
      path: "/docs/:id",
      name: "Documentation",
      component: DocumentationPage,
      meta: { title: "Documentation" },
      props: true,
    },
    {
      path: "/:pathMatch(.*)",
      name: "404",
      component: ErrorPage,
      meta: { title: "Not found", notAuthenticated: true },
      props: { error: "Not found!" },
    },
    {
      path: "/login",
      name: "401",
      component: ErrorPage,
      meta: { title: "Not authorized", notAuthenticated: true },
      props: { error: "Not authorized!" },
    },
    {
      path: "/forbidden",
      name: "403",
      component: ErrorPage,
      meta: { title: "Access denied", notAuthenticated: true },
      props: { error: "Access denied!" },
    },
  ],
});

export const tabs = [
  { name: "Home", icon: HomeIcon, link: "/" },
  { name: "Visualize", icon: PresentationChartLineIcon, link: "/visualize" },
  { name: "Documentation", icon: BookOpenIcon, link: "/docs" },
];
export const tabIndex = (path: string) => {
  const index = tabs.findIndex(
    ({ link }) =>
      path === link || (link !== "/" && path.startsWith(`${link}/`)),
  );
  return index === -1 ? null : index;
};

// Slide the main content left or right when switching between tabs.
const reducedMotion = usePreferredReducedMotion();
let navigationDone: (() => void) | null = null;
router.beforeResolve((to, from) => {
  const fromTab = tabIndex(from.path);
  const toTab = tabIndex(to.path);
  if (
    !document.startViewTransition ||
    from.matched.length === 0 ||
    fromTab === null ||
    toTab === null ||
    fromTab === toTab ||
    reducedMotion.value === "reduce"
  )
    return;
  const root = document.documentElement;
  root.dataset.slide = toTab > fromTab ? "left" : "right";
  return new Promise<void>((resolve) => {
    const transition = document.startViewTransition(async () => {
      const done = new Promise<void>((r) => (navigationDone = r));
      resolve();
      await done;
    });
    transition.ready.catch(() => {});
    void transition.finished.finally(() => delete root.dataset.slide);
  });
});
router.afterEach(async () => {
  await nextTick();
  navigationDone?.();
  navigationDone = null;
});

export default router;
