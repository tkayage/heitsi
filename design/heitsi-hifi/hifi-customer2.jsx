// hifi-customer2.jsx — Customer Portal: Dashboard, Vehicles (+ prototype Drivers/Reports = OUT OF PHASE-9 SCOPE)
// Imported from Claude Design project 82c7646b-... via DesignSync for the Phase-9 port (reference only).
// PHASE-9: port CustDashboard (landing) + CustVehicles (list). Drivers/Reports are not PORTAL reqs — defer.

const CustPage = ({ children, max = 1200 }) => (
  <div style={{ height: '100%', overflowY: 'auto' }}>
    <div style={{ maxWidth: max, margin: '0 auto', padding: '24px 26px', display: 'flex', flexDirection: 'column', gap: 18 }}>{children}</div>
  </div>
);

// ============================== DASHBOARD ==============================
function CustDashboard({ theme }) {
  const dark = theme === 'dark';
  const topVeh = [['TZ-4471', 'J. Mokassa', '184 km', 'moving'], ['TZ-2255', 'M. Lema', '171 km', 'moving'], ['TZ-8830', 'P. Kessy', '142 km', 'moving'], ['TZ-4490', 'R. Saidi', '96 km', 'idle']];
  const alerts = [['crit', 'SOS · TZ-4471', '2m'], ['warn', 'Overspeed · TZ-2210', '8m'], ['warn', 'Harsh braking · TZ-8830', '14m']];
  return (
    <CustPage>
      <div style={{ display: 'flex', alignItems: 'flex-end', gap: 12 }}>
        <div><div className="eyebrow">Kibo Logistics</div><h1 className="h1" style={{ fontSize: 24, marginTop: 4 }}>Fleet overview</h1></div>
        <div style={{ marginLeft: 'auto', display: 'flex', gap: 9 }}>
          <Btn sm icon="calendar">Today</Btn>
        </div>
      </div>
      <div style={{ display: 'grid', gridTemplateColumns: 'repeat(4,1fr)', gap: 14 }}>
        <Stat lab="Vehicles" icon="truck" val="47" spark={<Badge tone="ok" dot>38 moving</Badge>} />
        <Stat lab="Distance today" icon="route" val="4,210" unit="km" delta="6%" dir="up" />
        <Stat lab="Active drivers" icon="driver" val="41" />
        <Stat lab="Open alerts" icon="alert" val="5" spark={<Badge tone="crit">1 SOS</Badge>} />
      </div>
      <div style={{ display: 'grid', gridTemplateColumns: '1.5fr 1fr', gap: 16 }}>
        <Card title="Live fleet map" sub="47 vehicles tracked" bodyStyle={{ padding: 0 }} action={<Btn sm kind="ghost" iconR="chevr" onClick={() => hsGo({ custScreen: 'Map' })}>Open map</Btn>}>
          <div style={{ height: 280, position: 'relative' }}>
            {/* PHASE-9: embed the MapLibre live preview here; keep the staleness pill. */}
            <div className="map" style={{ borderRadius: 0 }}>
              <MapCanvas dark={dark} />
              <Marker x="34%" y="40%" tone="accent" sel icon="truck" />
              <Marker x="62%" y="56%" tone="warn" icon="truck" />
              <div style={{ position: 'absolute', left: 14, bottom: 14, background: 'var(--surface)', border: '1px solid var(--border)', borderRadius: 9, padding: '6px 11px', fontSize: 12, fontWeight: 600, display: 'flex', alignItems: 'center', gap: 7, boxShadow: 'var(--sh-md)' }}><Dot tone="ok" pulse /> Updated 4s ago</div>
            </div>
          </div>
        </Card>
        <Card title="Distance & trips" sub="Last 14 days">
          <div style={{ display: 'flex', alignItems: 'baseline', gap: 10, marginBottom: 6 }}>
            <span style={{ fontSize: 26, fontWeight: 800 }} className="tnum">52,840</span><span className="t3" style={{ fontSize: 12 }}>km</span>
            <Badge tone="ok" dot>+8.2%</Badge>
          </div>
          <AreaChart h={132} data={[30, 38, 34, 46, 42, 54, 50, 60, 56, 66, 62, 72, 68, 78]} />
        </Card>
      </div>
      <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr 1fr', gap: 16 }}>
        <Card title="Most active" sub="By distance today" bodyStyle={{ padding: 0 }}>
          {topVeh.map((v, i) => (
            <div key={v[0]} style={{ display: 'flex', alignItems: 'center', gap: 11, padding: '12px 17px', borderBottom: i < topVeh.length - 1 ? '1px solid var(--border)' : 'none' }}>
              <span className="tnum t4" style={{ fontSize: 13, fontWeight: 700, width: 16 }}>{i + 1}</span>
              <div style={{ flex: 1 }}><div className="mono strong" style={{ fontSize: 12.5 }}>{v[0]}</div><div className="t3" style={{ fontSize: 11.5 }}>{v[1]}</div></div>
              <span className="tnum strong" style={{ fontSize: 13 }}>{v[2]}</span><Dot tone={v[3] === 'moving' ? 'ok' : 'warn'} />
            </div>
          ))}
        </Card>
        <Card title="Recent alerts" sub="Last hour" bodyStyle={{ padding: 0 }} action={<Btn sm kind="ghost" iconR="chevr" onClick={() => hsGo({ custScreen: 'Alerts' })}>All</Btn>}>
          {alerts.map((a, i) => (
            <div key={i} style={{ display: 'flex', alignItems: 'center', gap: 11, padding: '12px 17px', borderBottom: i < alerts.length - 1 ? '1px solid var(--border)' : 'none' }}>
              <span style={{ width: 28, height: 28, borderRadius: 7, background: `var(--${a[0]}-soft)`, color: `var(--${a[0]})`, display: 'flex', alignItems: 'center', justifyContent: 'center' }}><Ico n={a[0] === 'crit' ? 'sos' : 'alert'} s={14} /></span>
              <span style={{ flex: 1, fontSize: 12.5, fontWeight: 600 }}>{a[1]}</span>
              <span className="t4 mono" style={{ fontSize: 11 }}>{a[2]}</span>
            </div>
          ))}
        </Card>
        <Card title="Fleet safety" sub="Avg. driver score">
          <div style={{ display: 'flex', alignItems: 'center', gap: 16 }}>
            <Gauge pct={87} label="87" sub="Good" color="var(--ok)" size={120} />
          </div>
        </Card>
      </div>
    </CustPage>
  );
}

// ============================== VEHICLES ==============================
const CVEH = [
  ['TZ-4471', 'J. Mokassa', 'moving', 64, 'A14 · Morogoro Rd', 92],
  ['TZ-2255', 'M. Lema', 'moving', 72, 'Nyerere Rd', 88],
  ['TZ-8830', 'P. Kessy', 'moving', 48, 'Bagamoyo Rd', 95],
  ['TZ-2210', 'S. Ndulu', 'idle', 0, 'Ubungo Depot', 67],
  ['TZ-4490', 'R. Saidi', 'moving', 31, 'Kilwa Rd', 79],
  ['TZ-3391', 'A. Juma', 'stopped', 0, 'Kariakoo Market', 41],
];
function CustVehicles({ theme }) {
  const [tab, setTab] = React.useState('All');
  const [q, setQ] = React.useState('');
  const vmap = { Moving: 'moving', Idle: 'idle', Stopped: 'stopped' };
  const list = CVEH.filter((v) => (tab === 'All' || v[2] === vmap[tab]) && (!q.trim() || (v[0] + ' ' + v[1]).toLowerCase().includes(q.toLowerCase())));
  return (
    <CustPage max={1280}>
      <div style={{ display: 'flex', alignItems: 'center', gap: 12 }}>
        <h1 className="h1" style={{ fontSize: 22 }}>Vehicles</h1><Badge tone="outline">{list.length}</Badge>
        <div style={{ marginLeft: 'auto', display: 'flex', gap: 9 }}>
          <Seg items={['All', 'Moving', 'Idle', 'Stopped']} value={tab} onChange={setTab} />
          <Search ph="Search…" w={180} value={q} onChange={setQ} />
        </div>
      </div>
      <div style={{ display: 'grid', gridTemplateColumns: 'repeat(3,1fr)', gap: 16 }}>
        {list.map((v) => {
          const tone = v[2] === 'moving' ? 'ok' : v[2] === 'idle' ? 'warn' : 'crit';
          return (
            <div key={v[0]} className="card" style={{ overflow: 'hidden', cursor: 'pointer' }} onClick={() => hsGo({ custScreen: 'Map' })}>
              <div style={{ padding: '14px 16px', display: 'flex', alignItems: 'center', gap: 11, borderBottom: '1px solid var(--border)' }}>
                <div style={{ width: 40, height: 40, borderRadius: 10, background: `var(--${tone}-soft)`, color: `var(--${tone})`, display: 'flex', alignItems: 'center', justifyContent: 'center' }}><Ico n="truck" s={20} /></div>
                <div style={{ flex: 1 }}><div className="mono" style={{ fontSize: 15, fontWeight: 700 }}>{v[0]}</div><div className="t3" style={{ fontSize: 12 }}>{v[1]}</div></div>
                {v[2] === 'moving' ? <Badge tone="ok" dot>Moving</Badge> : v[2] === 'idle' ? <Badge tone="warn" dot>Idle</Badge> : <Badge tone="crit" dot>Stopped</Badge>}
              </div>
              <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', borderBottom: '1px solid var(--border)' }}>
                {[['Speed', v[3], 'km/h'], ['Health', v[5], '%']].map(([l, val, u], i) => (
                  <div key={l} style={{ padding: '11px 14px', borderRight: i < 1 ? '1px solid var(--border)' : 'none' }}>
                    <div className="t4" style={{ fontSize: 10, fontWeight: 600, textTransform: 'uppercase', letterSpacing: '.05em' }}>{l}</div>
                    <div style={{ fontSize: 15, fontWeight: 800 }} className="tnum">{val}<span className="t4" style={{ fontSize: 10, fontWeight: 600 }}> {u}</span></div>
                  </div>
                ))}
              </div>
              <div style={{ padding: '11px 14px', display: 'flex', alignItems: 'center', gap: 8 }}>
                <Ico n="mappin" s={14} c="var(--text-3)" /><span className="t2" style={{ fontSize: 12, flex: 1, whiteSpace: 'nowrap', overflow: 'hidden', textOverflow: 'ellipsis' }}>{v[4]}</span>
              </div>
            </div>
          );
        })}
      </div>
    </CustPage>
  );
}

Object.assign(window, { CustPage, CustDashboard, CustVehicles });
