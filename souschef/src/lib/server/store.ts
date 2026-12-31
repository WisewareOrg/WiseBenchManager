/** Finished builds on disk, so a restart never reads them from Jenkins again. Writes go to a temporary file first. */
import { randomUUID } from 'node:crypto';
import { existsSync } from 'node:fs';
import { mkdir, readdir, readFile, rename, rm, writeFile } from 'node:fs/promises';
import { join } from 'node:path';
import { gunzipSync, gzipSync } from 'node:zlib';
import type { JunitReport, Meta } from '../analyse';
import type { Saved } from '../parse/console';
import type { BuildView } from '../types';

/** Bump when the parsers change what a view holds; the stored console is then read again, from disk, not Jenkins. */
export const PARSER_VERSION = 11;

/** Bump when the way a console is split into nodes changes: the stored console is wrong and Jenkins is asked again. */
export const MODEL_VERSION = 2;

/** What is kept of one finished build next to its console and test report. */
export interface StoredBuild {
  parser: number;
  model: number;
  meta: Omit<Meta, 'junit'>;
  view: BuildView;
  hasJunit: boolean;
}

/** The folder of finished builds. */
export class Store {
  private readonly dir: string;

  /** Reads and writes under `dir`. */
  constructor(dir: string) {
    this.dir = dir;
  }

  private where(job: string, number: number): string {
    return join(this.dir, encodeURIComponent(job), String(number));
  }

  private async put(path: string, data: string | Buffer): Promise<void> {
    // Two writers of one file must not share a temporary name, or the second rename finds the first's gone.
    const tmp = `${path}.${randomUUID()}.tmp`;
    await writeFile(tmp, data);
    await rename(tmp, path);
  }

  async save(job: string, number: number, stored: StoredBuild, model: Saved, junit: JunitReport | null): Promise<void> {
    const dir = this.where(job, number);
    await mkdir(dir, { recursive: true });
    await this.put(join(dir, 'model.json.gz'), gzipSync(JSON.stringify(model)));
    if (junit) await this.put(join(dir, 'junit.json.gz'), gzipSync(JSON.stringify(junit)));
    await this.put(join(dir, 'build.json'), JSON.stringify(stored));
  }

  /** Absent, or unreadable (a half-written folder): null, and the build is fetched again. */
  async load(job: string, number: number): Promise<StoredBuild | null> {
    try {
      return JSON.parse(await readFile(join(this.where(job, number), 'build.json'), 'utf8')) as StoredBuild;
    } catch {
      return null;
    }
  }

  async loadModel(job: string, number: number): Promise<Saved | null> {
    try {
      return JSON.parse(
        gunzipSync(await readFile(join(this.where(job, number), 'model.json.gz'))).toString('utf8'),
      ) as Saved;
    } catch {
      return null;
    }
  }

  async loadJunit(job: string, number: number): Promise<JunitReport | null> {
    try {
      return JSON.parse(
        gunzipSync(await readFile(join(this.where(job, number), 'junit.json.gz'))).toString('utf8'),
      ) as JunitReport;
    } catch {
      return null;
    }
  }

  async saveRecord(job: string, number: number, machine: string, text: string): Promise<void> {
    const dir = this.where(job, number);
    await mkdir(dir, { recursive: true });
    await this.put(join(dir, `record-${encodeURIComponent(machine)}.json`), text);
  }

  async loadRecord(job: string, number: number, machine: string): Promise<string | null> {
    try {
      return await readFile(join(this.where(job, number), `record-${encodeURIComponent(machine)}.json`), 'utf8');
    } catch {
      return null;
    }
  }

  async list(): Promise<Array<[string, number]>> {
    if (!existsSync(this.dir)) return [];
    const out: Array<[string, number]> = [];
    for (const j of await readdir(this.dir)) {
      for (const n of await readdir(join(this.dir, j)).catch(() => [])) {
        if (/^\d+$/.test(n)) out.push([decodeURIComponent(j), Number(n)]);
      }
    }
    return out;
  }

  async remove(job: string, number: number): Promise<void> {
    await rm(this.where(job, number), { recursive: true, force: true });
  }
}
