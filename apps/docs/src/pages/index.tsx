import type { ReactNode } from 'react';
import Link from '@docusaurus/Link';
import Layout from '@theme/Layout';
import Heading from '@theme/Heading';
import styles from './index.module.css';

interface FeatureItem {
  title: string;
  description: string;
  link: string;
  icon: ReactNode;
}

const features: FeatureItem[] = [
  {
    title: 'Agent Recording',
    description:
      'Capture every step, filesystem state, and nondeterministic effect (model, clock, HTTP, tools) into a single portable ZIP bundle.',
    link: '/docs/features#recording-and-inspecting',
    icon: (
      <svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2">
        <circle cx="12" cy="12" r="9" />
        <circle cx="12" cy="12" r="3" fill="currentColor" />
      </svg>
    ),
  },
  {
    title: 'Deterministic Replay',
    description:
      'Replay recorded harness effects from the bundle in order without re-calling recorded model or tool APIs.',
    link: '/docs/features#deterministic-replay-and-divergence',
    icon: (
      <svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2">
        <polygon points="5 3 19 12 5 21 5 3" />
      </svg>
    ),
  },
  {
    title: 'Divergence Detection',
    description:
      'Pinpoint the exact first step where behavior changes, classified by cause (world-mismatch, effect-mismatch, step-mismatch, exhausted).',
    link: '/docs/features#deterministic-replay-and-divergence',
    icon: (
      <svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2">
        <path d="M10.29 3.86L1.82 18a2 2 0 0 0 1.71 3h16.94a2 2 0 0 0 1.71-3L13.71 3.86a2 2 0 0 0-3.42 0z" />
        <line x1="12" y1="9" x2="12" y2="13" />
        <line x1="12" y1="17" x2="12.01" y2="17" />
      </svg>
    ),
  },
  {
    title: 'Immutable Snapshots',
    description:
      'Content-addressed BLAKE3 Merkle trees make snapshots and world forks O(1) struct copies while sharing every unchanged subtree.',
    link: '/docs/core-concepts',
    icon: (
      <svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2">
        <rect x="3" y="3" width="7" height="7" rx="1" />
        <rect x="14" y="3" width="7" height="7" rx="1" />
        <rect x="14" y="14" width="7" height="7" rx="1" />
        <rect x="3" y="14" width="7" height="7" rx="1" />
      </svg>
    ),
  },
  {
    title: 'Live Continuation',
    description:
      'Replay a verified prefix up to step K, then seamlessly switch to live recording into a new bundle without altering the original.',
    link: '/docs/features#live-continuation',
    icon: (
      <svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2">
        <polyline points="23 4 23 10 17 10" />
        <path d="M20.49 15a9 9 0 1 1-2.12-9.36L23 10" />
      </svg>
    ),
  },
  {
    title: 'What-If Replay',
    description:
      'Substitute a single recorded effect in memory (--substitute seq=file) to test counterfactual responses without modifying the bundle.',
    link: '/docs/features#what-if-replay',
    icon: (
      <svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2">
        <line x1="6" y1="3" x2="6" y2="15" />
        <circle cx="18" cy="6" r="3" />
        <circle cx="6" cy="18" r="3" />
        <path d="M18 9a9 9 0 0 1-9 9" />
      </svg>
    ),
  },
  {
    title: 'Secure Recording Bundles',
    description:
      'Fail-closed secret scanning and redaction policies, age X25519 / passphrase encryption, Ed25519 detached signatures, and root confinement.',
    link: '/docs/security',
    icon: (
      <svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2">
        <path d="M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10z" />
      </svg>
    ),
  },
  {
    title: 'Regression Testing',
    description:
      'Replay a corpus of bundles or merged multi-run archives in CI with parallel workers, Markdown PR reports, and expected-divergence approvals.',
    link: '/docs/features#corpus-verification-and-approvals',
    icon: (
      <svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2">
        <polyline points="20 6 9 17 4 12" />
      </svg>
    ),
  },
  {
    title: 'Cross-Language SDKs & MCP',
    description:
      'Use the Go library directly, connect Python and TypeScript agents over JSON-RPC 2.0 stdio, or expose ten confined MCP tools via zyg mcp.',
    link: '/docs/sdk',
    icon: (
      <svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2">
        <polyline points="16 18 22 12 16 6" />
        <polyline points="8 6 2 12 8 18" />
      </svg>
    ),
  },
];

const workflowSteps = [
  {
    step: '1',
    title: 'Record once',
    description: 'Run your agent under zyg record --dir ./workspace. Every step, world hash, and effect is bundled into run.zip.',
  },
  {
    step: '2',
    title: 'Replay deterministically',
    description: 'Re-run your agent against run.zip with recorded harness effects substituted from the bundle instead of live recorded APIs.',
  },
  {
    step: '3',
    title: 'Isolate divergence',
    description: 'When code changes alter output, Zygote reports the exact first diverging step, class, and file-level diff.',
  },
  {
    step: '4',
    title: 'Fork or continue live',
    description: 'Materialise any step with zyg fork or replay up to step K and branch live with --until K --continue-live.',
  },
];

function HomepageHeader(): ReactNode {
  return (
    <header className={styles.heroBanner}>
      <div className={styles.heroInner}>
        <Heading as="h1" className={styles.heroTitle}>
          <span className={styles.heroTitleGradient}>Zygote</span>
        </Heading>
        <p className={styles.heroTagline}>A flight recorder for AI agent runs</p>
        <p className={styles.heroSubtitle}>
          Record, replay, verify, and debug AI agent execution with content-addressed snapshots and
          deterministic effect replay.
        </p>
        <div className={styles.buttons}>
          <Link className={styles.buttonPrimary} to="/docs/introduction">
            <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
              <polyline points="9 18 15 12 9 6" />
            </svg>
            Get Started
          </Link>
          <a
            className={styles.buttonSecondary}
            href="https://github.com/mindfiredigital/zygote"
            target="_blank"
            rel="noopener noreferrer">
            <svg width="20" height="20" viewBox="0 0 24 24" fill="currentColor">
              <path d="M12 .297c-6.63 0-12 5.373-12 12 0 5.303 3.438 9.8 8.205 11.385.6.113.82-.258.82-.577 0-.285-.01-1.04-.015-2.04-3.338.724-4.042-1.61-4.042-1.61C4.422 18.07 3.633 17.7 3.633 17.7c-1.087-.744.084-.729.084-.729 1.205.084 1.838 1.236 1.838 1.236 1.07 1.835 2.809 1.305 3.495.998.108-.776.417-1.305.76-1.605-2.665-.3-5.466-1.332-5.466-5.93 0-1.31.465-2.38 1.235-3.22-.135-.303-.54-1.523.105-3.176 0 0 1.005-.322 3.3 1.23.96-.267 1.98-.399 3-.405 1.02.006 2.04.138 3 .405 2.28-1.552 3.285-1.23 3.285-1.23.645 1.653.24 2.873.12 3.176.765.84 1.23 1.91 1.23 3.22 0 4.61-2.805 5.625-5.475 5.92.42.36.81 1.096.81 2.22 0 1.606-.015 2.896-.015 3.286 0 .315.21.69.825.57C20.565 22.092 24 17.592 24 12.297c0-6.627-5.373-12-12-12" />
            </svg>
            GitHub
          </a>
        </div>

        <div className={styles.heroTerminal}>
          <div className={styles.terminalHeader}>
            <span className={styles.terminalDot} />
            <span className={styles.terminalDot} />
            <span className={styles.terminalDot} />
          </div>
          <div className={styles.terminalBody}>
            <div>
              <span className={styles.terminalPrompt}>$ </span>
              <span className={styles.terminalCommand}>
                zyg record --dir ./workspace --agent &quot;python3 $(pwd)/agent.py&quot; -o run.zip
              </span>
            </div>
            <div className={styles.terminalOutput}>Successfully recorded run to run.zip</div>
            <div style={{ marginTop: '0.5rem' }}>
              <span className={styles.terminalPrompt}>$ </span>
              <span className={styles.terminalCommand}>
                zyg replay run.zip --agent &quot;python3 $(pwd)/agent.py&quot;
              </span>
            </div>
            <div className={styles.terminalOutput}>Replay matched all steps perfectly.</div>
            <div style={{ marginTop: '0.5rem' }}>
              <span className={styles.terminalPrompt}>$ </span>
              <span className={styles.terminalCommand}>
                zyg diff run.zip 0 1
              </span>
            </div>
            <div className={styles.terminalDiverged}>+ report.txt</div>
          </div>
        </div>
      </div>
    </header>
  );
}

export default function Home(): ReactNode {
  return (
    <Layout
      title="Home | Zygote"
      description="Zygote — A flight recorder for AI agent runs. Record, replay, verify, and debug AI agent execution with content-addressed snapshots and deterministic effect replay.">
      <HomepageHeader />
      <main>
        <section className={styles.sectionAlt}>
          <div className="container">
            <div className={styles.sectionHeader}>
              <Heading as="h2" className={styles.sectionTitle}>
                Why Zygote?
              </Heading>
              <p className={styles.sectionSubtitle}>
                Agent runs mutate files and call nondeterministic models. Zygote separates deterministic
                agent logic from nondeterministic effects so every run can be replayed offline and bisected
                to the exact diverging step.
              </p>
            </div>
            <div className={styles.workflowGrid}>
              {workflowSteps.map((item) => (
                <div key={item.step} className={styles.featureCard}>
                  <div className={styles.stepBadge}>{item.step}</div>
                  <h3 className={styles.featureTitle}>{item.title}</h3>
                  <p className={styles.featureDesc}>{item.description}</p>
                </div>
              ))}
            </div>
          </div>
        </section>

        <section className={styles.section}>
          <div className="container">
            <div className={styles.sectionHeader}>
              <Heading as="h2" className={styles.sectionTitle}>
                Everything you need for deterministic agent runs
              </Heading>
              <p className={styles.sectionSubtitle}>
                Built for AI agent engineers, SDK consumers, MCP workflows, and CI regression gates.
              </p>
            </div>
            <div className="row">
              {features.map((feature) => (
                <div key={feature.title} className="col col--4" style={{ marginBottom: '1.5rem' }}>
                  <Link to={feature.link} style={{ textDecoration: 'none' }}>
                    <div className={styles.featureCard}>
                      <div className={styles.featureIcon}>{feature.icon}</div>
                      <h3 className={styles.featureTitle}>{feature.title}</h3>
                      <p className={styles.featureDesc}>{feature.description}</p>
                    </div>
                  </Link>
                </div>
              ))}
            </div>
          </div>
        </section>
      </main>

      <section className={styles.cta}>
        <div className={styles.ctaInner}>
          <Heading as="h2" className={styles.ctaTitle}>
            Ready to get started?
          </Heading>
          <p className={styles.ctaSubtitle}>
            Record your first agent run in minutes, replay recorded effects deterministically, and catch divergence at the exact step.
          </p>
          <Link className={styles.ctaButton} to="/docs/introduction">
            Get Started
          </Link>
        </div>
      </section>
    </Layout>
  );
}
