import { installPlugins } from './plugins.mjs'
import { identityFixture } from './oidc.mjs'
import { fixtureClient, localReceivers } from './operations.mjs'
import { execFileSync, spawn } from 'node:child_process'
import { generateKeyPairSync, randomBytes } from 'node:crypto'
import { once } from 'node:events'
import { accessSync, constants, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { get } from 'node:https'
import { createServer } from 'node:net'
import { tmpdir } from 'node:os'
import { join, resolve } from 'node:path'
import { setTimeout as delay } from 'node:timers/promises'

const root = resolve(import.meta.dirname, '../..')
const host = '127.0.0.1'
const temporaryKey = () => randomBytes(32).toString('hex')

// Ask the OS for unused loopback ports. Keep them reserved until all are known.
async function ports(count) {
  const sockets = []
  try {
    for (let i = 0; i < count; i++) {
      const server = createServer().listen(0, host)
      sockets.push(server)
      await once(server, 'listening')
    }
    return sockets.map(s => s.address().port)
  } finally {
    await Promise.all(sockets.map(s => new Promise(done => s.close(done))))
  }
}

async function ready(name, child, check) {
  const until = Date.now() + 60_000
  while (Date.now() < until) {
    if (child.exitCode != null || child.signalCode != null) {
      throw new Error(`${name} stopped during startup (exit ${child.exitCode ?? child.signalCode})`)
    }
    try {
      if (await check()) return
    } catch {
      // A startup probe can race the listener or generated serving certificate.
    }
    await delay(200)
  }
  throw new Error(`${name} did not become ready in 60 s`)
}

function apiReady(server, ca, token) {
  return new Promise((done, reject) => {
    const req = get(server + '/readyz', {
      ca: readFileSync(ca), headers: { Authorization: 'Bearer ' + token }, signal: AbortSignal.timeout(1500),
    }, res => {
      res.resume()
      done(res.statusCode === 200)
    })
    req.on('error', reject)
  })
}

async function stop(child) {
  if (!child.pid || child.exitCode != null || child.signalCode != null) return
  const exit = once(child, 'exit')
  child.kill('SIGTERM')
  const timer = setTimeout(() => child.kill('SIGKILL'), 8000)
  try {
    await exit
  } finally {
    clearTimeout(timer)
  }
}

// No externally supplied cluster or application URL is accepted. Only the
// Go and web builds run in the checkout. Every service gets a private HOME.
export async function startSandbox(t, { replicas = false } = {}) {
  const assets = process.env.KUBEBUILDER_ASSETS
  if (!assets) throw new Error('Set KUBEBUILDER_ASSETS to the envtest binary directory. See tests/integration/README.md.')
  const etcd = resolve(assets, 'etcd')
  const apiserver = resolve(assets, 'kube-apiserver')
  for (const file of [etcd, apiserver]) accessSync(file, constants.X_OK)
  const dir = mkdtempSync(join(tmpdir(), 'cilikube-e2e-'))
  installPlugins(root, dir)
  const children = []
  const emergencyStop = () => {
    for (const child of children) {
      if (child.pid && child.exitCode == null && child.signalCode == null) child.kill('SIGKILL')
    }
  }
  process.on('exit', emergencyStop)
  t.after(async () => {
    try {
      for (const child of children.reverse()) await stop(child)
    } finally {
      emergencyStop()
      process.off('exit', emergencyStop)
      rmSync(dir, { recursive: true, force: true })
    }
  })
  const env = { HOME: dir, PATH: process.env.PATH, KUBECONFIG: join(dir, 'unused'), TMPDIR: dir }
  const start = (exe, args, overrides = {}) => {
    const child = spawn(exe, args, { cwd: dir, env: { ...env, ...overrides }, stdio: 'ignore' })
    children.push(child)
    return child
  }
  const bin = join(dir, 'cilikube')
  const frontend = join(dir, 'web')
  execFileSync('go', ['build', '-o', bin, './cmd/server'], { cwd: root, stdio: 'inherit' })
  execFileSync('pnpm', ['--dir', 'web', 'exec', 'vite', 'build', '--outDir', frontend, '--emptyOutDir', '--logLevel', 'warn'], {
    cwd: root, stdio: 'inherit', env: { ...process.env, VITE_BASE_API: '' },
  })
  const [peer, client, first, second, backend] = await ports(5)
  const peerURL = `http://${host}:${peer}`
  const clientURL = `http://${host}:${client}`
  const store = start(etcd, [
    '--name=local', '--data-dir=etcd', '--listen-client-urls=' + clientURL,
    '--advertise-client-urls=' + clientURL, '--listen-peer-urls=' + peerURL,
    '--initial-advertise-peer-urls=' + peerURL, '--initial-cluster=local=' + peerURL,
  ])
  const isReady = async url => {
    const res = await fetch(url, { signal: AbortSignal.timeout(1500), redirect: 'error' })
    await res.body?.cancel()
    return res.ok
  }
  await ready('etcd', store, () => isReady(clientURL + '/health'))
  const { privateKey } = generateKeyPairSync('rsa', { modulusLength: 2048 })
  writeFileSync(join(dir, 'service.key'), privateKey.export({ type: 'pkcs8', format: 'pem' }), { mode: 0o600 })
  const fixtures = []
  const clusters = await Promise.all([first, second].map(async (port, i) => {
    const name = 'cluster-' + (i + 1)
    const token = temporaryKey()
    const server = `https://${host}:${port}`
    const ca = join(dir, name, 'apiserver.crt')
    mkdirSync(join(dir, name))
    writeFileSync(join(dir, name, 'auth.csv'), token + ',integration,1,system:masters\n', { mode: 0o600 })
    const child = start(apiserver, [
      '--bind-address=' + host, '--advertise-address=192.0.2.1', '--secure-port=' + port, '--cert-dir=' + join(dir, name),
      '--etcd-servers=' + clientURL, '--etcd-prefix=/' + name, '--service-cluster-ip-range=10.0.0.0/24',
      '--service-account-issuer=https://kubernetes.default.svc', '--service-account-key-file=service.key',
      '--service-account-signing-key-file=service.key', '--token-auth-file=' + name + '/auth.csv',
      '--authorization-mode=RBAC', '--anonymous-auth=false',
    ])
    await ready(name, child, () => apiReady(server, ca, token))
    fixtures[i] = fixtureClient(server, readFileSync(ca), token)
    const config = {
      apiVersion: 'v1', kind: 'Config', 'current-context': name,
      clusters: [{ name, cluster: { server, 'certificate-authority-data': readFileSync(ca).toString('base64') } }],
      users: [{ name, user: { token } }], contexts: [{ name, context: { cluster: name, user: name } }],
    }
    return { name, kubeconfigData: Buffer.from(JSON.stringify(config)).toString('base64') }
  }))

  const config = {
    server: { host, port: String(backend), mode: 'release', web_root: frontend, read_timeout: 30, write_timeout: 30 },
    kubernetes: { kubeconfig: env.KUBECONFIG },
    ai: { enabled: true, provider: 'mock' },
    database: { enabled: true, type: 'sqlite', database: join(dir, 'test.db') },
    storage: { type: 'database' }, jwt: { expire_duration: '1h', issuer: 'cilikube' },
  }
  const identity = await identityFixture(t, dir, 'http://' + host + ':' + backend)
  config.oidc = identity.config
  writeFileSync(join(dir, 'config.yaml'), JSON.stringify(config), { mode: 0o600 })
  const settings = {
    ...identity.env, SSL_CERT_FILE: identity.trust(),
    CILIKUBE_CASBIN_MODEL: join(root, 'pkg/auth/model.conf'),
    JWT_SECRET: temporaryKey(), ENCRYPTION_KEY: temporaryKey().slice(0, 32),
  }
  if (replicas) {
    const socket = process.env.CILIKUBE_TEST_PG_SOCKET
    const container = process.env.CILIKUBE_TEST_PG_CONTAINER
    if (!/^\/[\w./-]+\/pg$/.test(socket) || !/^[a-f0-9]{64}$/.test(container)) throw new Error('Run postgres.sh')
    const mount = execFileSync('docker', ['inspect', '-f',
      '{{range .Mounts}}{{if eq .Destination "/var/run/postgresql"}}{{.Source}}{{end}}{{end}}', container]).toString().trim()
    if (mount !== socket) throw new Error('PostgreSQL fixture mount mismatch')
    const pg = (...cmd) => execFileSync('docker', ['exec', '-u', 'postgres', container, ...cmd], { timeout: 30_000 })
    config.high_availability = true
    config.database = { enabled: true, type: 'postgresql', host: socket, username: 'postgres', database: 'postgres' }
    const { base, cert, token, events } = await localReceivers(t, dir)
    const startReplica = async ({ database = 'postgres', drift = false, rehearsal = false, port } = {}) => {
      port ??= (await ports(1))[0]
      const path = 'replica-' + port + '.yaml'
      const cfg = { ...config, server: { ...config.server, port: String(port) }, database: { ...config.database, database } }
      writeFileSync(join(dir, path), JSON.stringify(cfg), { mode: 0o600 })
      const proc = start(bin, ['-config', path], {
        ...settings, SSL_CERT_FILE: identity.trust(cert),
        ...(!rehearsal && { CILIKUBE_AUDIT_WEBHOOK_URL: base + '/audit', CILIKUBE_AUDIT_WEBHOOK_TOKEN: token }),
        ...(drift && { JWT_SECRET: temporaryKey() }),
      })
      const url = 'http://' + host + ':' + port
      if (drift) {
        const [code] = await once(proc, 'exit', { signal: AbortSignal.timeout(20_000) })
        if (code == null || code === 0) throw new Error('Inconsistent replica did not reject startup')
        return
      }
      await ready('Replica', proc, () => isReady(url + '/ready'))
      return {
        url, stop: () => stop(proc), crash: async () => {
          const stopped = once(proc, 'exit')
          proc.kill('SIGKILL')
          await stopped
        },
      }
    }
    const pair = await Promise.all([backend, ...(await ports(1))].map(port => startReplica({ port })))
    return { identity, pg, events, pair, startReplica, clusters, fixtures }
  }
  const app = start(bin, ['-config', 'config.yaml'], settings)
  const url = `http://${host}:${backend}`
  await ready('CiliKube', app, () => isReady(url + '/ready'))
  // Use the actual server-generated cluster ID. Preserve the private DB and
  // JWT secret through one restart, as in a configuration rollout.
  async function restartWithReceivers(id) {
    await stop(app)
    const { base, cert, token, events, queries, incident } = await localReceivers(t, dir)
    const alertToken = temporaryKey()
    config.loki = { [id]: { url: base, tenant: 'test-tenant', cluster_label: 'cluster', cluster_value: 'one',
      pod_uid_label: 'k8s_pod_uid', trace_url: 'https://traces.example/trace/{traceId}' } }
    writeFileSync(join(dir, 'config.yaml'), JSON.stringify(config), { mode: 0o600 })
    const next = start(bin, ['-config', 'config.yaml'], {
      CILIKUBE_ALERTMANAGER_TOKENS: JSON.stringify({ [id]: alertToken }),
      ...settings, SSL_CERT_FILE: identity.trust(cert), CILIKUBE_LOKI_TOKENS: JSON.stringify({ [id]: token }),
      CILIKUBE_AUDIT_WEBHOOK_URL: base + '/audit', CILIKUBE_AUDIT_WEBHOOK_TOKEN: token,
    })
    await ready('CiliKube after restart', next, () => isReady(url + '/ready'))
    return { events, queries, incident, alertToken }
  }
  // Optional upstream controllers run on the second disposable cluster only.
  // No kubeconfig, CSI endpoint or credential is inherited from the host.
  function startControllers() {
    const kubeconfig = join(dir, 'snapshotter.yaml')
    const binary = name => resolve(process.env.CILIKUBE_TEST_CSI_DIR, name)
    for (const name of ['fixture-csi', 'snapshot-controller', 'csi-snapshotter']) accessSync(binary(name), constants.X_OK)
    const target = Buffer.from(clusters[1].kubeconfigData, 'base64')
    if (JSON.parse(target).clusters[0].cluster.server !== `https://${host}:${second}`) throw new Error('Unexpected CSI cluster')
    writeFileSync(kubeconfig, target, { mode: 0o600 })
    const args = ['--kubeconfig=' + kubeconfig, '--leader-election=false']
    return [
      start(binary('fixture-csi'), []),
      start(binary('snapshot-controller'), args),
      start(binary('csi-snapshotter'), [...args, '--csi-address=' + join(dir, 'fixture-csi.sock')]),
    ]
  }
  return { identity, url, clusters, fixtures, restartWithReceivers, startControllers }
}
