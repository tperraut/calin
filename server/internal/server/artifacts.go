package server

import "calin/internal/proto"

func (r *request) sessionArtifacts() response {
	return listResult(r.app.manager.Artifacts(r.Context(), r.id()))
}

func (r *request) artifactFile() response {
	q := r.query()
	repo, path := q.optional("repo"), q.text("path")
	if q.bad.code != 0 {
		return q.bad
	}
	if repo != nil && *repo == "" {
		repo = nil
	}
	kind, _ := proto.ArtifactKindOf(path)
	policy := "default-src 'none'; style-src 'unsafe-inline'; img-src data:; frame-ancestors 'self'; sandbox"
	if kind == proto.ArtifactKindHtml {
		if r.Header.Get("Sec-Fetch-Dest") == "document" {
			return plain(403, "A page opens only inside Calin's Artifacts view.")
		}
		policy = "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data:; font-src data:; media-src data:; base-uri 'none'; form-action 'none'; frame-ancestors 'self'; sandbox allow-scripts"
	}
	typ, data, err := r.app.manager.ArtifactFile(r.Context(), r.id(), repo, path)
	if err != nil {
		return coreFailure(err)
	}
	r.out.Set("X-Frame-Options", "SAMEORIGIN")
	return r.download(typ, data, "inline", policy)
}

func (r *request) download(typ string, data []byte, disposition, policy string) response {
	r.out.Set("Content-Disposition", disposition)
	r.out.Set("Content-Security-Policy", policy)
	return response{code: 200, contentType: typ, body: data}
}
