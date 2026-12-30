import { defineConfig, loadEnv } from 'vite';
import type { Plugin } from 'vite';
import { writeFileSync } from 'node:fs';
import react from '@vitejs/plugin-react-swc';
import path from 'path';
import { version } from './package.json' with { type: 'json' };

/**
 * With VITE_PUBLIC_SITE=true, lets search engines index the front page and nothing else, and adds
 * its canonical link and share image. Without it the build stays private: see index.html and
 * public/robots.txt.
 */
function publicSite(siteUrl: string): Plugin {
  let outDir = 'dist';
  return {
    name: 'public-site',
    apply: 'build',
    configResolved(config) {
      outDir = path.resolve(config.root, config.build.outDir);
    },
    transformIndexHtml(html) {
      // Only the front page sets its largest text in this font
      const preload = `<link rel="preload" href="/fonts/pixelify-sans-latin.woff2" as="font" type="font/woff2" crossorigin />`;
      const tags = siteUrl
        ? `<link rel="canonical" href="${siteUrl}/" />
    <meta property="og:url" content="${siteUrl}/" />
    <meta property="og:image" content="${siteUrl}/landing/share.png" />
    <meta name="twitter:card" content="summary_large_image" />`
        : '';
      return html.replace(
        /<!-- private:start -->[\s\S]*?<!-- private:end -->/,
        `${preload}\n    ${tags}`,
      );
    },
    // After Vite has copied public/, whose robots.txt disallows everything
    closeBundle() {
      writeFileSync(
        path.join(outDir, 'robots.txt'),
        `# Only the front page is public; the console behind it needs a login.
User-agent: *
Allow: /$
Allow: /assets/
Allow: /fonts/
Allow: /landing/
Allow: /favicon.svg
Disallow: /
`,
      );
    },
  };
}

export default defineConfig(({ mode }) => {
  const env = loadEnv(mode, process.cwd(), 'VITE_');
  const isPublic = env.VITE_PUBLIC_SITE === 'true';
  const siteUrl = (env.VITE_SITE_URL ?? '').replace(/\/$/, '');
  if (siteUrl && !/^https:\/\/[a-z0-9.-]+(:\d+)?$/i.test(siteUrl)) {
    throw new Error('VITE_SITE_URL must be an origin such as https://example.com');
  }
  return {
    define: { __APP_VERSION__: JSON.stringify(version) },
    server: {
      host: '::',
      port: 5173,
      hmr: {
        overlay: false,
      },
      proxy: {
        '/api': {
          target: 'http://localhost:8080',
          changeOrigin: true,
          rewrite: (path) => path.replace(/^\/api/, ''),
        },
      },
    },
    plugins: [react(), isPublic && publicSite(siteUrl)],
    resolve: {
      alias: {
        '@': path.resolve(__dirname, './src'),
      },
    },
  };
});
