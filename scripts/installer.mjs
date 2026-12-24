import { readFileSync } from 'node:fs';

// Serve only the required build inputs, with no repository credentials or host config.
export const installer = readFileSync(new URL('../agent/install.sh', import.meta.url), 'utf8')
  .replace('# BUILD_INPUTS', () => [
    ['Dockerfile', readFileSync(new URL('../agent/Dockerfile', import.meta.url), 'utf8')],
    ['go.mod', readFileSync(new URL('../agent/go.mod', import.meta.url), 'utf8')],
    ['report.go', readFileSync(new URL('../agent/report.go', import.meta.url), 'utf8')],
    ['services.go', readFileSync(new URL('../agent/services.go', import.meta.url), 'utf8')],
    ['main.go', readFileSync(new URL('../agent/main.go', import.meta.url), 'utf8')]
  ].map(([name, source]) => `cat > "$build/${name}" <<'OVERLINE_EOF'\n${source}\nOVERLINE_EOF`).join('\n'));
