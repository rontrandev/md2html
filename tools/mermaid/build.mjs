import { readFile, readdir, writeFile } from 'node:fs/promises';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { build } from 'esbuild';

const directory = dirname(fileURLToPath(import.meta.url));
const output = resolve(directory, '../../internal/convert/assets');
const result = await build({
  absWorkingDir: directory,
  stdin: {
    contents: "import mermaid from 'mermaid'; globalThis.mdToHTMLMermaid = mermaid;",
    resolveDir: directory,
  },
  bundle: true,
  format: 'iife',
  minify: true,
  target: 'es2024',
  legalComments: 'eof',
  define: { 'process.env.NODE_ENV': '"production"' },
  metafile: true,
  write: false,
});

if (result.outputFiles.length !== 1) throw new Error('Expected one JavaScript bundle.');
const [bundle] = result.outputFiles;

const packageDirs = new Set();
for (const path of Object.keys(result.metafile.inputs)) {
  const match = path.match(/^(.*node_modules\/(?:@[^/]+\/)?[^/]+)\//);
  if (match) packageDirs.add(match[1]);
}

const notices = ['# Mermaid browser bundle notices', '',
  'This file was generated from the packages included in the browser bundle.'];
for (const packageDir of [...packageDirs].sort()) {
  const root = join(directory, packageDir);
  const info = JSON.parse(await readFile(join(root, 'package.json'), 'utf8'));
  notices.push('', `## ${info.name} ${info.version}`, '', `Declared license: ${info.license ?? 'see license text'}`);
  const files = (await readdir(root)).filter((file) => /^licen[sc]e|^copying|^notice/i.test(file)).sort();
  for (const file of files) {
    const license = (await readFile(join(root, file), 'utf8')).trimEnd();
    notices.push('', `--- ${file} ---`, '', license);
  }
  if (files.length === 0) throw new Error(`No redistribution notice found for ${info.name}.`);
}

const noticeText = `${notices.join('\n')}\n`;
if (noticeText.includes('*/')) throw new Error('A redistribution notice would close the JavaScript comment.');
const distributable = `${bundle.text}\n/*!\n${noticeText}*/\n`;
if (/<\/script/i.test(distributable)) throw new Error('The bundle would close the HTML script element.');

await writeFile(join(output, 'mermaid.min.js'), distributable);
await writeFile(join(output, 'mermaid-notices.txt'), noticeText);
