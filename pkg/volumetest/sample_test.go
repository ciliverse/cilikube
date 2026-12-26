package volumetest

import (
	"github.com/stretchr/testify/require"
	"os"
	"path/filepath"
	"testing"
)

func TestRestoreSample(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	before, err := Check(src, true)
	require.NoError(t, err)
	require.True(t, before.Valid() && before.ReadWrite)
	_, err = Check(src, true)
	require.Error(t, err)
	_, err = Check(dst, false)
	require.Error(t, err)
	data, err := os.ReadFile(filepath.Join(src, marker))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dst, marker), data, 0600))
	after, err := Check(dst, false)
	require.NoError(t, err)
	require.Equal(t, before, after)
	require.NoError(t, os.WriteFile(filepath.Join(dst, marker), append(data, ' '), 0600))
	changed, err := Check(dst, false)
	require.NoError(t, err)
	require.NotEqual(t, before.SHA256, changed.SHA256)
	items, err := os.ReadDir(dst)
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.NoError(t, os.Remove(filepath.Join(dst, marker)))
	require.NoError(t, os.Symlink(filepath.Join(src, marker), filepath.Join(dst, marker)))
	_, err = Check(dst, false)
	require.Error(t, err)
}
