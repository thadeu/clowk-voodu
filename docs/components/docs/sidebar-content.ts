import type { LucideIcon } from 'lucide-react';
import {
  Rocket,
  FileCode2,
  Terminal,
  Blocks,
  BookOpen,
  HelpCircle,
  ShieldCheck,
  HandHelping,
  AlertTriangle,
  Layers,
  Network,
  Database,
  Workflow,
  ScrollText,
  Box,
  PlayCircle,
  Settings2,
  Globe,
  Server,
  Container,
  KeyRound,
  RefreshCcw,
  GitBranch,
  Plug,
  Clock,
  Cpu,
  Activity,
  Sparkles,
  Scaling,
  Send,
  Hammer,
  Link2,
  Braces,
  Package,
  FileText,
  Gauge,
  Disc3,
  GitMerge,
  Webhook,
  FolderOpen,
  Sparkle,
  Lock,
  HeartPulse,
  Layers3,
  GitFork,
  Factory,
} from 'lucide-react';

export interface ListItem {
  title: string;
  href: string;
  icon?: LucideIcon;
}

export interface SidebarSection {
  title: string;
  icon: LucideIcon;
  list: ListItem[];
}

export const contents: SidebarSection[] = [
  {
    title: 'Getting Started',
    icon: Rocket,
    list: [
      { title: 'Introduction', href: '/docs', icon: BookOpen },
      { title: 'Install', href: '/docs/getting-started/install', icon: PlayCircle },
      { title: 'First deploy', href: '/docs/getting-started/first-deploy', icon: Server },
      { title: 'Remotes', href: '/docs/getting-started/remotes', icon: Globe },
      { title: 'Cross-VM networking', href: '/docs/getting-started/cross-vm', icon: Network },
    ],
  },
  {
    title: 'Architecture',
    icon: Cpu,
    list: [
      { title: 'Overview', href: '/docs/architecture/overview', icon: Layers },
      { title: 'Controller', href: '/docs/architecture/controller', icon: Server },
      { title: 'Reconciler', href: '/docs/architecture/reconciler', icon: GitMerge },
      { title: 'HTTP API', href: '/docs/architecture/api', icon: Webhook },
      { title: 'Observability API (PAT v1)', href: '/docs/architecture/api-pat-v1', icon: KeyRound },
    ],
  },
  {
    title: 'Examples',
    icon: FolderOpen,
    list: [
      { title: 'Overview', href: '/docs/examples/overview', icon: Layers },
      { title: 'Hello world', href: '/docs/examples/hello-world', icon: Sparkle },
      { title: 'Procfile deploy', href: '/docs/examples/procfile', icon: ScrollText },
      { title: 'Ingress routing', href: '/docs/examples/ingress-routing', icon: Network },
      { title: 'Build modes', href: '/docs/examples/build-modes', icon: Hammer },
      { title: 'Private registry', href: '/docs/examples/private-registry', icon: Lock },
      { title: 'Assets', href: '/docs/examples/assets', icon: Package },
      { title: 'Health checks', href: '/docs/examples/health-checks', icon: HeartPulse },
      { title: 'Init containers', href: '/docs/examples/init-containers', icon: Sparkles },
      { title: 'Autoscale', href: '/docs/examples/autoscale', icon: Scaling },
      { title: 'On-deploy webhooks', href: '/docs/examples/on-deploy', icon: Webhook },
      { title: 'Stateful services', href: '/docs/examples/stateful-services', icon: Database },
      { title: 'Multi-environment', href: '/docs/examples/multi-environment', icon: Layers3 },
      { title: 'Shared scope', href: '/docs/examples/shared-scope', icon: GitFork },
      { title: 'Production stack', href: '/docs/examples/production-stack', icon: Factory },
      { title: 'GitHub Actions', href: '/docs/examples/github-actions', icon: Workflow },
    ],
  },
  {
    title: 'Manifests (HCL)',
    icon: FileCode2,
    list: [
      // ── Concepts: read first ──────────────────────────────
      { title: 'Overview', href: '/docs/manifests/overview', icon: Layers },
      { title: 'Interpolation', href: '/docs/manifests/interpolation', icon: Braces },

      // ── Workloads: what runs ──────────────────────────────
      { title: 'deployment', href: '/docs/manifests/deployment', icon: Server },
      { title: 'app', href: '/docs/manifests/app', icon: Box },
      { title: 'Procfile', href: '/docs/manifests/procfile', icon: ScrollText },
      { title: 'statefulset', href: '/docs/manifests/statefulset', icon: Disc3 },
      { title: 'jobs & cronjobs', href: '/docs/manifests/jobs', icon: Workflow },

      // ── Networking: how it's reached ──────────────────────
      { title: 'ingress & TLS', href: '/docs/manifests/ingress', icon: Network },

      // ── Stateful services (plugin-managed) ────────────────
      { title: 'postgres', href: '/docs/manifests/postgres', icon: Database },
      { title: 'redis', href: '/docs/manifests/redis', icon: Database },

      // ── Supply chain: how it's built ──────────────────────
      { title: 'build', href: '/docs/manifests/build', icon: Hammer },
      { title: 'registry', href: '/docs/manifests/registry', icon: Container },
      { title: 'asset', href: '/docs/manifests/asset', icon: Package },

      // ── Runtime tuning: per-container caps & health ───────
      { title: 'resources', href: '/docs/manifests/resources', icon: Gauge },
      { title: 'logs', href: '/docs/manifests/logs', icon: FileText },
      { title: 'probes', href: '/docs/manifests/probes', icon: Activity },
      { title: 'drain', href: '/docs/manifests/drain', icon: Clock },
      { title: 'init containers', href: '/docs/manifests/init', icon: Sparkles },
      { title: 'autoscale', href: '/docs/manifests/autoscale', icon: Scaling },

      // ── Lifecycle hooks: events around rollouts & runtime ─
      { title: 'release', href: '/docs/manifests/release', icon: Send },
      { title: 'on_deploy', href: '/docs/manifests/on-deploy', icon: Webhook },
      { title: 'on_probe', href: '/docs/manifests/on-probe', icon: Webhook },

      // ── Cross-cutting: relations & config ─────────────────
      { title: 'depends_on', href: '/docs/manifests/depends-on', icon: Link2 },
      { title: 'config & secrets', href: '/docs/manifests/config', icon: KeyRound },

      // ── Extension: blocks a plugin owns ───────────────────
      { title: 'Plugin blocks', href: '/docs/manifests/plugin-blocks', icon: Plug },
    ],
  },
  {
    title: 'Console',
    icon: Globe,
    list: [
      { title: 'Traffic Analytics', href: '/docs/console/traffic', icon: Activity },
      { title: 'Traffic WAF', href: '/docs/console/waf', icon: ShieldCheck },
    ],
  },
  {
    title: 'CLI',
    icon: Terminal,
    list: [
      { title: 'apply', href: '/docs/cli/apply', icon: RefreshCcw },
      { title: 'diff', href: '/docs/cli/diff', icon: GitBranch },
      { title: 'logs', href: '/docs/cli/logs', icon: ScrollText },
      { title: 'config', href: '/docs/cli/config', icon: Settings2 },
      { title: 'remote', href: '/docs/cli/remote', icon: Globe },
      { title: 'wire', href: '/docs/cli/wire', icon: Network },
      { title: 'traffic & waf', href: '/docs/cli/traffic', icon: ShieldCheck },
      { title: 'plugins', href: '/docs/cli/plugins', icon: Plug },
    ],
  },
  {
    title: 'Plugins',
    icon: Blocks,
    list: [
      { title: 'voodu-postgres', href: '/docs/plugins/postgres', icon: Database },
      { title: 'voodu-redis', href: '/docs/plugins/redis', icon: Database },
      { title: 'voodu-caddy', href: '/docs/plugins/caddy', icon: Container },
      { title: 'Build your own', href: '/docs/plugins/build-your-own', icon: Plug },
    ],
  },
  {
    title: 'Reference',
    icon: BookOpen,
    list: [
      { title: 'FAQ', href: '/docs/reference/faq', icon: HelpCircle },
      { title: 'Migrate from Procfile', href: '/docs/reference/migrate-from-procfile', icon: GitMerge },
      { title: 'Migrate from Kamal', href: '/docs/reference/migrate-from-kamal', icon: GitFork },
      { title: 'Security', href: '/docs/reference/security', icon: ShieldCheck },
      { title: 'Cron syntax', href: '/docs/reference/cron', icon: Clock },
      { title: 'Errors', href: '/docs/reference/errors', icon: AlertTriangle },
      { title: 'Contributing', href: '/docs/reference/contributing', icon: HandHelping },
      { title: 'Single sign-on', href: '/sso', icon: Lock },
      { title: 'Enterprise licence', href: '/license/enterprise', icon: KeyRound },
    ],
  },
];
