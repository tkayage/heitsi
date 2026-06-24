// hifi-customer.jsx — Customer Portal hi-fi screen: Live Map
// Imported from Claude Design project 82c7646b-3922-4683-9819-f9913a8f1596 (Heitsi - Hi-Fi Prototype)
// via DesignSync MCP for the Phase-9 port. Reference only — port to MapLibre + RSC/bffFetch.

const FLEET = [
  { id: 'TZ-4471', driver: 'J. Mokassa', route: 'Dar Express', spd: 64, status: 'moving', tone: 'ok', x: '38%', y: '34%', loc: 'A14 · Morogoro Rd' },
  { id: 'TZ-2210', driver: 'S. Ndulu', route: 'North Run', spd: 0, status: 'idle', tone: 'warn', x: '62%', y: '52%', loc: 'Ubungo Depot' },
  { id: 'TZ-8830', driver: 'P. Kessy', route: 'Coast Loop', spd: 48, status: 'moving', tone: 'ok', x: '54%', y: '24%', loc: 'Bagamoyo Rd' },
  { id: 'TZ-3391', driver: 'A. Juma', route: 'Lake Route', spd: 0, status: 'stopped', tone: 'crit', x: '28%', y: '62%', loc: 'Kariakoo Market' },
  { id: 'TZ-2255', driver: 'M. Lema', route: 'North Run', spd: 72, status: 'moving', tone: 'ok', x: '72%', y: '38%', loc: 'Nyerere Rd' },
  { id: 'TZ-4490', driver: 'R. Saidi', route: 'South Yard', spd: 31, status: 'moving', tone: 'ok', x: '46%', y: '70%', loc: 'Kilwa Rd' },
];

function CustMap({ theme }) {
  const dark = theme === 'dark';
  const [sel, setSel] = React.useState(0);
  const [tab, setTab] = React.useState('All');
  const v = FLEET[sel];
  return (
    <div style={{ display: 'flex', width: '100%', height: '100%' }}>
      {/* vehicle rail */}
      <aside style={{ width: 320, flex: '0 0 320px', background: 'var(--surface)', borderRight: '1px solid var(--border)', display: 'flex', flexDirection: 'column' }}>
        <div style={{ padding: '16px 16px 12px', borderBottom: '1px solid var(--border)' }}>
          <div style={{ display: 'flex', alignItems: 'center', gap: 8, marginBottom: 12 }}>
            <h2 className="h2" style={{ fontSize: 16 }}>Live fleet</h2>
            <Badge tone="ok" dot>6 active</Badge>
            <IconBtn n="refresh" sm bare style={{ marginLeft: 'auto' }} />
          </div>
          <div className="search" style={{ width: '100%' }}><Ico n="search" s={15} /><span style={{ flex: 1 }}>Search vehicle or driver…</span></div>
          <div style={{ display: 'flex', gap: 6, marginTop: 10 }}>
            <Seg items={['All', 'Moving', 'Idle', 'Stopped']} value={tab} onChange={setTab} />
          </div>
        </div>
        <div style={{ flex: 1, overflowY: 'auto' }}>
          {FLEET.map((f, i) => (
            <div key={f.id} onClick={() => setSel(i)} style={{
              display: 'flex', alignItems: 'center', gap: 11, padding: '13px 16px', cursor: 'pointer',
              borderBottom: '1px solid var(--border)', borderLeft: '3px solid ' + (sel === i ? 'var(--accent)' : 'transparent'),
              background: sel === i ? 'var(--accent-soft)' : 'transparent',
            }}>
              <div style={{ width: 38, height: 38, borderRadius: 9, background: sel === i ? 'var(--surface)' : 'var(--surface-3)', display: 'flex', alignItems: 'center', justifyContent: 'center', flex: '0 0 auto', position: 'relative' }}>
                <Ico n="truck" s={19} c={`var(--${f.tone === 'ok' ? 'ok' : f.tone})`} />
              </div>
              <div style={{ flex: 1, minWidth: 0 }}>
                <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
                  <span className="mono" style={{ fontSize: 13, fontWeight: 700, whiteSpace: 'nowrap' }}>{f.id}</span>
                  <Dot tone={f.tone} pulse={f.status === 'moving'} />
                </div>
                <div className="t3" style={{ fontSize: 11.5, whiteSpace: 'nowrap', overflow: 'hidden', textOverflow: 'ellipsis' }}>{f.driver} · {f.loc}</div>
              </div>
              <div style={{ textAlign: 'right' }}>
                <div className="tnum" style={{ fontSize: 14, fontWeight: 800 }}>{f.spd}</div>
                <div className="t4" style={{ fontSize: 9.5, fontWeight: 600 }}>km/h</div>
              </div>
            </div>
          ))}
        </div>
      </aside>

      {/* map */}
      <div style={{ flex: 1, position: 'relative' }}>
        <div className="map">
          <MapCanvas dark={dark} />
          {FLEET.map((f, i) => (
            <Marker key={f.id} x={f.x} y={f.y} tone={f.tone === 'ok' ? 'accent' : f.tone} sel={sel === i}
              label={f.id} sub={`${f.spd} km/h · ${f.route}`} onClick={() => setSel(i)} icon="truck" />
          ))}
          {/* route trail for selected */}
          <svg width="100%" height="100%" style={{ position: 'absolute', inset: 0, pointerEvents: 'none' }} preserveAspectRatio="none">
            <path d="M18% 78% C 28% 60%, 30% 50%, 38% 34%" fill="none" stroke="var(--accent)" strokeWidth="3" strokeDasharray="2 8" strokeLinecap="round" opacity="0.7" style={{ display: sel === 0 ? 'block' : 'none' }} />
          </svg>

          {/* top controls */}
          <div style={{ position: 'absolute', top: 16, left: 16, right: 16, zIndex: 10, display: 'flex', alignItems: 'center', gap: 10 }}>
            <div style={{ display: 'flex', gap: 8, background: 'var(--surface)', border: '1px solid var(--border)', borderRadius: 'var(--r-sm)', padding: 5, boxShadow: 'var(--sh-md)' }}>
              <Chip on icon="truck">Vehicles</Chip>
              <Chip icon="route">Routes</Chip>
              <Chip icon="alert">Geofences</Chip>
            </div>
            <div style={{ marginLeft: 'auto', display: 'flex', gap: 8 }}>
              {/* STALENESS PILL — Phase-9 SSE connection/freshness surface: Live / Stale / Reconnecting / Polling */}
              <div style={{ background: 'var(--surface)', border: '1px solid var(--border)', borderRadius: 'var(--r-sm)', padding: '7px 12px', boxShadow: 'var(--sh-md)', display: 'flex', alignItems: 'center', gap: 8, fontSize: 12.5, fontWeight: 600 }}>
                <Dot tone="ok" pulse /> Live · updated 4s ago
              </div>
              <IconBtn n="layers" style={{ boxShadow: 'var(--sh-md)' }} />
            </div>
          </div>

          {/* zoom controls */}
          <div className="mctl" style={{ right: 16, top: 76 }}>
            <button><Ico n="plus" s={17} /></button>
            <button><Ico n="nav" s={15} /></button>
          </div>

          {/* selected vehicle floating card */}
          <div style={{ position: 'absolute', left: 16, bottom: 16, width: 360, zIndex: 10, background: 'var(--surface)', border: '1px solid var(--border)', borderRadius: 'var(--r-lg)', boxShadow: 'var(--sh-lg)', overflow: 'hidden' }}>
            <div style={{ padding: '14px 16px', display: 'flex', alignItems: 'center', gap: 11, borderBottom: '1px solid var(--border)' }}>
              <div style={{ width: 40, height: 40, borderRadius: 10, background: 'var(--accent-soft)', color: 'var(--accent)', display: 'flex', alignItems: 'center', justifyContent: 'center' }}><Ico n="truck" s={20} /></div>
              <div style={{ flex: 1 }}>
                <div style={{ display: 'flex', alignItems: 'center', gap: 7 }}><span className="mono" style={{ fontSize: 15, fontWeight: 700 }}>{v.id}</span>{v.status === 'moving' ? <Badge tone="ok" dot>Moving</Badge> : v.status === 'idle' ? <Badge tone="warn" dot>Idle</Badge> : <Badge tone="crit" dot>Stopped</Badge>}</div>
                <div className="t3" style={{ fontSize: 12 }}>{v.driver} · {v.route}</div>
              </div>
              <IconBtn n="expand" sm bare />
            </div>
            <div style={{ display: 'grid', gridTemplateColumns: 'repeat(3,1fr)', borderBottom: '1px solid var(--border)' }}>
              {[['Speed', v.spd, 'km/h'], ['Heading', 'NE', '120°'], ['Today', '184', 'km']].map(([l, val, u], i) => (
                <div key={l} style={{ padding: '11px 14px', borderRight: i < 2 ? '1px solid var(--border)' : 'none' }}>
                  <div className="t4" style={{ fontSize: 10.5, fontWeight: 600, textTransform: 'uppercase', letterSpacing: '.06em' }}>{l}</div>
                  <div style={{ fontSize: 17, fontWeight: 800 }} className="tnum">{val}<span className="t3" style={{ fontSize: 11, fontWeight: 600, marginLeft: 2 }}>{u}</span></div>
                </div>
              ))}
            </div>
            <div style={{ padding: '11px 14px', display: 'flex', alignItems: 'center', gap: 8 }}>
              <Ico n="mappin" s={15} c="var(--text-3)" /><span className="t2" style={{ fontSize: 12.5, flex: 1 }}>{v.loc}, Dar es Salaam</span>
            </div>
            {/* Phase-9 actions: Replay (GPS route) + Alerts. NO "Live video" (deferred video milestone). */}
            <div style={{ padding: '0 14px 14px', display: 'flex', gap: 8 }}>
              <Btn sm icon="route" onClick={() => hsGo({ custScreen: 'Playback' })}>Replay</Btn>
              <Btn sm icon="bell" onClick={() => hsGo({ custScreen: 'Alerts' })}>Alerts</Btn>
            </div>
          </div>
        </div>
      </div>
    </div>
  );
}

Object.assign(window, { CustMap });
