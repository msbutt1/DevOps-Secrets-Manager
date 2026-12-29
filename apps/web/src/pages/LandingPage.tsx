import type { ReactNode } from 'react';
import { Link } from 'react-router-dom';
import { CopyButton } from '@/components/CopyButton';
import { SealedVault } from '@/components/landing/SealedVault';
import { Mark } from '@/components/Taskbar';
import { useDocumentTitle } from '@/hooks/use-document-title';
import { REPO_URL } from '@/lib/site';

const INSTALL = `git clone ${REPO_URL}.git
cd DevOps-Secrets-Manager
cp .env.example .env
# In .env, set MASTER_KEK and JWT_SECRET to two different keys.
# Make each one with: openssl rand -hex 32
docker compose up --build -d`;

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
    title: 'Tokens for pipelines',
    text: 'Each token reads one environment and nothing else. Give it an expiry date, or revoke it.',
  },
  {
    title: 'Dates that get noticed',
    text: 'Set an expiry date or a rotation interval. The dashboard shows what is late and what is next.',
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

const LIMITS = [
  'It has not been independently audited, and one person maintains it.',
  'It is not zero-knowledge. Whoever controls the server can decrypt what it stores.',
  'There is no multi-factor authentication or single sign-on yet.',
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
      <span>{title}</span>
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
  <section id={id} aria-labelledby={`${id}-title`} className="px-4 pt-20">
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
          <a href="#quick-start" className="landing-link hidden sm:flex">
            Quick start
          </a>
          <a href={REPO_URL} className="landing-link">
            GitHub
          </a>
          <Link to="/login" className="win-button landing-button !min-w-0">
            Log in
          </Link>
        </nav>
      </header>

      <main id="content" tabIndex={-1} className="outline-none">
        <div className="px-4 pt-14 sm:pt-20 text-center text-white">
          <h1 className="font-display font-semibold text-balance leading-[1.05] text-[clamp(2.25rem,7vw,4.5rem)]">
            Your team’s secrets, on your own server
          </h1>
          <p className="mx-auto mt-5 max-w-[60ch] text-[17px] leading-relaxed text-pretty">
            Vault Console keeps API keys and database passwords encrypted, lets you decide who can
            read each one, and logs every time someone does. It has a web console, a command line
            tool and a REST API.
          </p>
          <div className="mt-7 grid grid-cols-1 sm:grid-cols-2 gap-2 mx-auto max-w-[360px] text-foreground">
            <a href="#quick-start" className="win-button landing-button font-bold">
              Quick start
            </a>
            <a href={REPO_URL} className="win-button landing-button">
              View on GitHub
            </a>
          </div>
          <p className="mt-4 text-[14px]">
            Free, MIT licensed, and{' '}
            <a href="#limits" className="underline">
              not independently audited
            </a>
            .
          </p>
        </div>

        <Section
          id="security"
          title={
            <>
              What a <span className="whitespace-nowrap">break-in</span> would reveal
            </>
          }
        >
          <SealedVault />
        </Section>

        <Section id="console" title="One block for every secret">
          <div className="mx-auto max-w-[1040px]">
            <Window title="Dashboard, with demo data">
              <picture>
                <source
                  media="(max-width: 639px)"
                  srcSet="/landing/dashboard-phone.webp"
                  width={718}
                  height={1174}
                />
                <img
                  src="/landing/dashboard.webp"
                  width={1440}
                  height={900}
                  loading="lazy"
                  decoding="async"
                  alt="The dashboard. A map shows each secret as a coloured block, grouped by vault, marked as expired, overdue, due soon, on schedule or without a schedule."
                  className="win-border-sunken block h-auto w-full"
                />
              </picture>
            </Window>
            <dl className="mt-2 win-border-raised bg-background grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-x-8 gap-y-6 p-6">
              {FEATURES.map(({ title, text }) => (
                <div key={title}>
                  <dt className="font-bold text-[15px]">{title}</dt>
                  <dd className="mt-1">{text}</dd>
                </div>
              ))}
            </dl>
          </div>
        </Section>

        <Section id="quick-start" title="Quick start">
          <div className="mx-auto max-w-[720px] space-y-2">
            <Window title="On a machine with Docker">
              <Command code={INSTALL} label="Copy commands" />
              <p className="mt-4">
                Open <span className="font-mono">http://localhost:3000</span> and register. Until
                you set up email, the link that confirms your account is printed by{' '}
                <span className="font-mono">docker compose logs api</span>. Before you put it on the
                internet, read the{' '}
                <a href={`${REPO_URL}/blob/main/docs/deployment.md`}>deployment guide</a>.
              </p>
            </Window>
            <Window title="In your pipeline">
              <Command code={PIPELINE} label="Copy commands" />
              <p className="mt-4">
                Your script gets the values as environment variables. They are never written to
                disk.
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

        <div className="px-4 py-20">
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-2 mx-auto max-w-[360px]">
            <a href="#quick-start" className="win-button landing-button font-bold">
              Quick start
            </a>
            <a href={REPO_URL} className="win-button landing-button">
              View on GitHub
            </a>
          </div>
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
