'use client';
import { Button } from '@/lib/Button';
import { Label } from '@/lib/Label';

// GetPeerInfo masks stored secrets with this value; sending it back keeps the stored secret.
export const REDACTED = '********';

// Change clears the secret and shows the input; a file input left empty removes the stored file.
export function SavedSecret({
  onChange,
  isFile,
}: {
  onChange: () => void;
  isFile?: boolean;
}) {
  return (
    <div style={{ display: 'flex', alignItems: 'center', gap: '0.5rem' }}>
      <Label colorName='lowContrast'>Saved</Label>
      <Button onClick={onChange}>
        {isFile ? 'Replace or remove' : 'Change'}
      </Button>
    </div>
  );
}
