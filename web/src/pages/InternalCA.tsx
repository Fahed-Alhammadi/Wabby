import { useQuery } from '@tanstack/react-query'
import { Download, KeyRound, MonitorSmartphone } from 'lucide-react'
import { get } from '../api'
import { fmtDate } from '../lib'
import { Card, Code, CopyButton, DefList, Load, Notice, PageHeader } from '../ui'

export default function InternalCA() {
  const ca = useQuery({ queryKey: ['certificates', 'ca'], queryFn: () => get<{ pem: string; notAfter: string; fingerprint: string }>('/certificates/ca') })
  return (
    <>
      <PageHeader title="Internal CA" description="Wabby's own certificate authority, for names that only exist on your network (for example nas.home.arpa). Certificates from it are issued at once and renewed automatically." />
      <div className="grid max-w-[1100px] gap-4 xl:grid-cols-2">
        <Card title="The authority" icon={KeyRound} actions={<a href="/api/v1/certificates/ca?download=1" className="inline-flex h-8 items-center gap-2 rounded-input border border-line px-2.5 text-[13px] font-medium hover:bg-raised"><Download size={16} aria-hidden />Download wabby-ca.pem</a>}>
          <Load q={ca}>
            {(d) => (
              <div className="space-y-4">
                <DefList items={[['Valid until', fmtDate(d.notAfter)], ['Fingerprint (SHA-256)', <Code>{d.fingerprint}</Code>], ['Leaf certificates', 'Valid 90 days, renewed automatically before they expire']]} />
                <div className="flex flex-wrap gap-3"><CopyButton text={d.fingerprint} label="Copy fingerprint" /></div>
                <details><summary>View PEM certificate</summary><Code block>{d.pem.trim()}</Code></details>
                <CopyButton text={d.pem} label="Copy certificate" />
              </div>
            )}
          </Load>
        </Card>
        <Card title="Make your devices trust it" icon={MonitorSmartphone}>
          <div className="space-y-3 text-[13px]">
            <p className="text-muted">Until a device trusts this authority, its browser shows a warning for websites that use it. Download the file above and install it once per device:</p>
            <ul className="list-disc space-y-2 pl-5">
              <li><b>macOS:</b> open the file, add it to the “System” keychain, then set it to “Always Trust”.</li>
              <li><b>Windows:</b> open the file, “Install Certificate”, “Local Machine”, store “Trusted Root Certification Authorities”.</li>
              <li><b>iPhone / iPad:</b> send the file to the device, install the profile in Settings, then switch it on under General, About, Certificate Trust Settings.</li>
              <li><b>Android:</b> Settings, Security, Encryption & credentials, Install a certificate, CA certificate.</li>
              <li><b>Linux:</b> copy it to <Code>/usr/local/share/ca-certificates/wabby-ca.crt</Code> and run <Code>update-ca-certificates</Code>. Firefox keeps its own list under Settings, Certificates.</li>
            </ul>
            <Notice tone="warn" title="Keep it to devices you control">Whoever holds the authority's private key could issue certificates those devices accept. The key never leaves Wabby; it is part of every backup, encrypted.</Notice>
            <p className="text-muted">The authority is created on first use and is valid for ten years. Restoring a backup brings the same authority back, so devices keep trusting it.</p>
          </div>
        </Card>
      </div>
    </>
  )
}
