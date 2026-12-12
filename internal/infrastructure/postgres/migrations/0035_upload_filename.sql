-- Original name belongs to the receipt, not the canonical content identity.
ALTER TABLE jobs ADD COLUMN upload_filename text CHECK(octet_length(upload_filename)<=255 AND upload_filename !~ '[[:cntrl:]/]' AND position(chr(92) in upload_filename)=0);
