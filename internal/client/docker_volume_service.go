package client

import (
	"context"
	"log"

	"github.com/moby/moby/client"
)

// Local Volume Service.
type volumeService struct {
	cli *client.Client
}

func (s *volumeService) List(ctx context.Context) ([]Volume, error) {
	log.Printf("[docker] VolumeList")
	du, err := s.cli.DiskUsage(ctx, client.DiskUsageOptions{
		Volumes: true,
		// Without Verbose, API 1.52+ omits the individual items.
		Verbose: true,
	})
	if err != nil {
		return nil, err
	}

	volumes := du.Volumes.Items
	result := make([]Volume, len(volumes))
	for i, v := range volumes {
		size := int64(0)
		usedCount := 0

		if v.UsageData != nil {
			size = v.UsageData.Size
			usedCount = int(v.UsageData.RefCount)
		}

		result[i] = Volume{
			Name:      v.Name,
			Driver:    v.Driver,
			MountPath: v.Mountpoint,
			Size:      size,
			UsedCount: usedCount,
		}
	}

	log.Printf("[docker] DiskUsage: returned count=%d", len(result))
	return result, nil
}

func (s *volumeService) Remove(ctx context.Context, name string, force bool) error {
	log.Printf("[docker] VolumeRemove: name=%q force=%v", name, force)
	_, err := s.cli.VolumeRemove(ctx, name, client.VolumeRemoveOptions{Force: force})
	log.Printf("[docker] VolumeRemove: done err=%v", err)
	return err
}

func (s *volumeService) Prune(ctx context.Context, opts PruneOptions) (PruneReport, error) {
	log.Printf("[docker] VolumesPrune: all=%v", opts.All)
	result, err := s.cli.VolumePrune(ctx, client.VolumePruneOptions{All: opts.All})
	if err != nil {
		return PruneReport{}, err
	}
	r := result.Report
	log.Printf("[docker] VolumesPrune: deleted=%d spaceReclaimed=%d", len(r.VolumesDeleted), r.SpaceReclaimed)
	return PruneReport{ItemsDeleted: len(r.VolumesDeleted), SpaceReclaimed: r.SpaceReclaimed}, nil
}
