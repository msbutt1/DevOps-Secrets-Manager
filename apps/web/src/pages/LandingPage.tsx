import type { ReactNode } from 'react';
import { Link } from 'react-router-dom';
import { CopyButton } from '@/components/CopyButton';
import { SealedVault } from '@/components/landing/SealedVault';
import { HealthMap } from '@/components/health/HealthMap';
import { Mark } from '@/components/Taskbar';
import { useDocumentTitle } from '@/hooks/use-document-title';
import { demoHealthMap } from '@/lib/demo-health';
import { DEMO_PATH, REPO_URL } from '@/lib/site';

const INSTALL = [
  {
    title: '1. Get it',
    code: `git clone ${REPO_URL}.git
cd DevOps-Secrets-Manager
cp .env.example .env`,
    label: 'Copy step 1',
  },
  {
    title: '2. Set two keys',
    text: 'Run this twice. Put one result in .env as MASTER_KEK and the other as JWT_SECRET.',
    code: 'openssl rand -hex 32',
    label: 'Copy step 2',
  },
  {
    title: '3. Start it',
    code: 'docker compose up --build -d',
    label: 'Copy step 3',
  },
];

const PIPELINE = `export SECRETS_API_URL="https://secrets.example.com/api"
export SECRETS_TOKEN="dsm_st_..."
secrets run -- ./deploy.sh`;

const FEATURES = [
  {
    title: 'Roles on each vault',
    text: 'Owner, admin, developer, on-call or viewer. Joining the organization does not open every vault.',
  },
  {
    title: 'A record of every reveal',
    text: 'Who opened which value, when and from where. Filter by person, vault, action or date.',
  },
  {
    title: 'Every earlier value',
    text: 'See when a value changed and who changed it. Restore an old one as a new version.',
  },
  {
    title: 'Keys you can replace',
    text: 'Rotate a vault key from the console while people keep working. Rotate the master key with one command and two restarts.',
  },
];

const EXAMPLE = demoHealthMap();

const LIMITS = [
  'It has not been independently audited, and one person maintains it.',
  'It is not zero-knowledge. Whoever controls the server can decrypt what it stores.',
  'Two-factor login is off until you or a team owner asks for it. There is no single sign-on.',
  'Names, descriptions and labels are not encrypted. Only values are.',
  'Someone who can write to the database can edit the audit log.',
  'If you lose the master key, the values are gone. Back it up apart from the database.',
];

const Window = ({
  title,
  children,
  className = '',
}: {
  title: string;
  children: ReactNode;
  className?: string;
}) => (
  <div className={`win-border-raised bg-background ${className}`}>
    <div className="win-title-bar !text-[13px]">
      <h3>{title}</h3>
    </div>
    <div className="p-4 sm:p-6">{children}</div>
  </div>
);

const Section = ({
  id,
  title,
  children,
}: {
  id: string;
  title: ReactNode;
  children: ReactNode;
}) => (
  <section id={id} aria-labelledby={`${id}-title`} className="px-4 pt-16 sm:pt-20">
    <h2 id={`${id}-title`} className="landing-h2">
      {title}
    </h2>
    {children}
  </section>
);

const Command = ({ code, label }: { code: string; label: string }) => (
  <div className="win-border-sunken bg-black text-white">
    <pre className="overflow-x-auto p-4 font-mono text-[13px] leading-relaxed" tabIndex={0}>
      {code}
    </pre>
    <div className="flex justify-end bg-background p-1 text-foreground">
      <CopyButton value={code} label={label} variant="button" />
    </div>
  </div>
);

export const LandingPage = () => {
  useDocumentTitle();

  return (
    <div className="landing min-h-dvh overflow-x-clip bg-desktop">
      <a href="#content" className="skip-link">
        Skip to content
      </a>
      <header className="sticky top-0 z-40 win-border-raised bg-background flex items-center gap-1 px-2 py-1 text-[13px]">
        <span className="flex items-center gap-2 font-bold whitespace-nowrap">
          <Mark size={18} />
          Vault Console
        </span>
        <nav aria-label="Page" className="ml-auto flex items-center gap-1">
          <a href="#security" className="landing-link hidden sm:flex">
            Security
          </a>
          <a href="#quick-start" className="landing-link flex">
            Quick start
          </a>
          <a href={REPO_URL} className="landing-link hidden sm:flex">
            GitHub
          </a>
          <Link to="/login" className="win-button landing-button !min-w-0">
            Log in
          </Link>
        </nav>
      </header>

      <main id="content" tabIndex={-1} className="outline-none">
        <div className="px-4 pt-8 sm:pt-10 text-center text-white">
          <h1 className="font-display font-semibold text-balance leading-[1.05] text-[clamp(2.1rem,5.2vw,3.5rem)]">
            Your team’s secrets, on your own server
          </h1>
          <p className="mx-auto mt-4 max-w-[64ch] text-[17px] leading-relaxed text-pretty">
            Vault Console keeps API keys and database passwords encrypted, lets you decide who can
            read each one, and logs every time someone does. It has a web console, a command line
            tool and a REST API.
          </p>
          <div className="mt-5 grid grid-cols-2 gap-2 mx-auto max-w-[360px] text-foreground">
            {/* A full page load: the demo sets itself up before the app starts */}
            <a href={DEMO_PATH} className="win-button landing-button col-span-2 font-bold">
              Try the demo
            </a>
            <a href="#quick-start" className="win-button landing-button font-bold">
              Quick start
            </a>
            <a href={REPO_URL} className="win-button landing-button">
              View on GitHub
            </a>
          </div>
          <p className="mt-3 text-[14px]">
            Free, MIT licensed, and{' '}
            <a href="#limits" className="underline">
              not independently audited
            </a>
            .
          </p>
        </div>

        <section id="security" aria-labelledby="security-title" className="px-4 pt-6">
          <h2 id="security-title" className="sr-only">
            What a break-in would reveal
          </h2>
          <SealedVault />
        </section>

        <Section id="console" title="One block for every secret">
          <div className="mx-auto max-w-[720px] lg:max-w-[1040px]">
            <Window title="Dashboard, with example data">
              <p className="mb-3 text-center">
                Each block is one secret. Its pattern tells you what it needs.
              </p>
              <HealthMap data={EXAMPLE} demo />
              <dl className="mt-6 grid grid-cols-1 gap-x-8 gap-y-5 sm:grid-cols-2">
                {FEATURES.map(({ title, text }) => (
                  <div key={title}>
                    <dt className="font-bold">{title}</dt>
                    <dd className="mt-1">{text}</dd>
                  </div>
                ))}
              </dl>
            </Window>
          </div>
        </Section>

        <Section id="quick-start" title="Quick start">
          <div className="mx-auto max-w-[720px] space-y-2">
            <Window title="On a machine with Docker">
              <ol className="space-y-4">
                {INSTALL.map(({ title, text, code, label }) => (
                  <li key={title}>
                    <h4 className="font-bold">{title}</h4>
                    {text && <p>{text}</p>}
                    <div className="mt-1">
                      <Command code={code} label={label} />
                    </div>
                  </li>
                ))}
              </ol>
              <p className="mt-4">
                Open <span className="font-mono">http://localhost:3000</span> and register. Until
                you set up email, the link that confirms your account is printed by{' '}
                <span className="font-mono">docker compose logs api</span>. Before you put it on the
                internet, read the{' '}
                <a href={`${REPO_URL}/blob/main/docs/deployment.md`}>deployment guide</a>.
              </p>
            </Window>
            <Window title="In your pipeline">
              <Command code={PIPELINE} label="Copy pipeline commands" />
              <p className="mt-4">
                Your script gets the values as environment variables, and the tool never writes them
                to disk. A token reads one environment and nothing else. Give it an expiry date, or
                revoke it.
              </p>
            </Window>
          </div>
        </Section>

        <Section id="limits" title="Before you trust it">
          <div className="mx-auto max-w-[720px]">
            <Window title="What it does not do">
              <ul className="list-disc space-y-2 pl-5">
                {LIMITS.map((limit) => (
                  <li key={limit}>{limit}</li>
                ))}
              </ul>
              <p className="mt-5">
                Need single sign-on, credentials created on demand, or a company to call? Look at
                HashiCorp Vault or Infisical. Leaving is simple too: export any environment as a{' '}
                <span className="font-mono">.env</span> file, and the database is ordinary
                PostgreSQL.
              </p>
              <p className="mt-3">
                The <a href={`${REPO_URL}/blob/main/SECURITY.md`}>security document</a> has the full
                threat model and explains how to report a problem privately.
              </p>
            </Window>
          </div>
        </Section>

        <div className="mx-auto max-w-[720px] px-4 py-16 sm:py-20 text-center">
          <Window title="Next">
            <p className="text-[17px] text-balance">
              Read the threat model, then try it with a secret you can afford to lose.
            </p>
            <div className="mx-auto mt-4 grid max-w-[360px] grid-cols-2 gap-2">
              <a href="#quick-start" className="win-button landing-button font-bold">
                Quick start
              </a>
              <a href={`${REPO_URL}/blob/main/SECURITY.md`} className="win-button landing-button">
                Threat model
              </a>
            </div>
          </Window>
        </div>
      </main>

      <footer className="win-border-raised bg-background flex flex-wrap justify-center gap-x-2 px-2 py-1 text-[13px]">
        <a href={`${REPO_URL}/blob/main/SECURITY.md`} className="landing-link">
          Security
        </a>
        <a href={`${REPO_URL}/blob/main/LICENSE`} className="landing-link">
          MIT licence
        </a>
        <Link to="/legal" className="landing-link">
          Privacy and terms
        </Link>
      </footer>
    </div>
  );
};

export default LandingPage;
