'use client';
import { Button } from '@/lib/Button';
import { Label } from '@/lib/Label';

// GetPeerInfo masks stored secrets with this value; sending it back keeps the stored secret.
export const REDACTED = '********';

export function SavedSecret({ onChange }: { onChange: () => void }) {
  return (
    <div style={{ display: 'flex', alignItems: 'center', gap: '0.5rem' }}>
      <Label colorName='lowContrast'>Saved</Label>
      <Button onClick={onChange}>Change</Button>
    </div>
  );
}
